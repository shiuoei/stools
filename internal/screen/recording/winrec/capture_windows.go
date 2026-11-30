//go:build windows && amd64

package winrec

import (
	"errors"
	"image"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

var d3d = windows.NewLazySystemDLL("d3d11.dll")
var createDevice = d3d.NewProc("D3D11CreateDevice")
var wrapDevice = d3d.NewProc("CreateDirect3D11DeviceFromDXGIDevice")
var user = windows.NewLazySystemDLL("user32.dll")
var isWindow = user.NewProc("IsWindow")
var isIconic = user.NewProc("IsIconic")
var getWindowPID = user.NewProc("GetWindowThreadProcessId")
var itemInteropID = iid("{3628E81B-3CAC-4C60-B7F4-23CE0E0C3356}")
var itemID = iid("{79C3F95B-31F7-4EC2-A464-632EF5D30760}")
var poolStaticsID = iid("{589B103F-6BBC-5DF5-A991-02E28B3B66D5}")
var dxgiDeviceID = iid("{54EC77FA-1377-44E6-8C32-88FD5F44C84C}")
var surfaceAccessID = iid("{A9B3D012-3DF2-4EE3-B8D1-8695F457D3C1}")
var textureID = iid("{6F15AAF2-D208-4E89-9AB4-489535D34F9C}")
var cursorSessionID = iid("{2C39AE40-7D2E-5044-804E-8B6799D4CF9E}")

type size struct{ W, H int32 }
type textureDesc struct {
	Width, Height, MipLevels, ArraySize, Format, SampleCount, SampleQuality, Usage, BindFlags, CPUAccessFlags, MiscFlags uint32
}
type mapped struct {
	Data                 uintptr
	RowPitch, DepthPitch uint32
}
type box struct{ Left, Top, Front, Right, Bottom, Back uint32 }

type capture struct {
	device, context, winDevice, item, pool, session, staging uintptr
	r                                                        image.Rectangle
	size                                                     size
	source                                                   recorder.Source
	pixels                                                   []byte
}

func newCapture(c recorder.Config) (_ *capture, err error) {
	x := &capture{source: c.Source}
	defer func() {
		if err != nil {
			x.close()
		}
	}()
	x.r, err = c.Rectangle()
	if err != nil {
		return nil, err
	}
	if c.Source.Kind == "window" {
		if err = validateWindow(c.Source); err != nil {
			return nil, err
		}
	}
	for _, p := range []*windows.LazyProc{createDevice, wrapDevice} {
		if p.Find() != nil {
			return nil, errors.New("系统缺少 Direct3D 录制接口")
		}
	}
	var level uint32
	hr, _, _ := createDevice.Call(0, 1, 0, 0x20, 0, 0, 7, uintptr(unsafe.Pointer(&x.device)), uintptr(unsafe.Pointer(&level)), uintptr(unsafe.Pointer(&x.context)))
	if err = check(hr, "无法创建录制 GPU"); err != nil {
		return nil, err
	}
	dx, err := query(x.device, &dxgiDeviceID)
	if err != nil {
		return nil, err
	}
	defer release(&dx)
	hr, _, _ = wrapDevice.Call(dx, uintptr(unsafe.Pointer(&x.winDevice)))
	if err = check(hr, "无法创建 WinRT GPU"); err != nil {
		return nil, err
	}
	f, err := factory("Windows.Graphics.Capture.GraphicsCaptureItem", &itemInteropID)
	if err != nil {
		return nil, err
	}
	defer release(&f)
	method := 4 // IGraphicsCaptureItemInterop::CreateForMonitor
	if c.Source.Kind == "window" {
		method = 3
	}
	if err = check(call(f, method, uintptr(c.Source.Handle), uintptr(unsafe.Pointer(&itemID)), uintptr(unsafe.Pointer(&x.item))), "录制目标不可用"); err != nil {
		return nil, err
	}
	if err = check(call(x.item, 7, uintptr(unsafe.Pointer(&x.size))), "无法读取录制尺寸"); err != nil {
		return nil, err
	}
	if int(x.size.W) != c.Source.Width || int(x.size.H) != c.Source.Height {
		return nil, errors.New("录制目标尺寸已变化，请刷新并重新选择")
	}
	f2, err := factory("Windows.Graphics.Capture.Direct3D11CaptureFramePool", &poolStaticsID)
	if err != nil {
		return nil, err
	}
	defer release(&f2)
	packed := uint64(uint32(x.size.W)) | uint64(uint32(x.size.H))<<32
	if err = check(call(f2, 6, x.winDevice, 87, 2, uintptr(packed), uintptr(unsafe.Pointer(&x.pool))), "无法创建采集帧池"); err != nil {
		return nil, err
	}
	if err = check(call(x.pool, 10, x.item, uintptr(unsafe.Pointer(&x.session))), "无法创建录制会话"); err != nil {
		return nil, err
	}
	s2, err := query(x.session, &cursorSessionID)
	if err != nil {
		return nil, errors.New("系统版本不支持录制光标开关")
	}
	defer release(&s2)
	var cursor uintptr
	if c.Cursor {
		cursor = 1
	}
	if err = check(call(s2, 7, cursor), "无法设置录制光标"); err != nil {
		return nil, err
	}
	desc := textureDesc{Width: uint32(x.r.Dx()), Height: uint32(x.r.Dy()), MipLevels: 1, ArraySize: 1, Format: 87, SampleCount: 1, Usage: 3, CPUAccessFlags: 0x20000}
	if err = check(call(x.device, 5, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&x.staging))), "无法创建选区缓冲"); err != nil {
		return nil, err
	}
	x.pixels = make([]byte, x.r.Dx()*x.r.Dy()*4)
	return x, nil
}

func (x *capture) start() error { return check(call(x.session, 6), "无法开始屏幕采集") }

// next crops on the GPU before any pixels cross into CPU memory. At most the
// latest two WGC frames and one reusable crop buffer exist; no desktop snapshot.
func (x *capture) next() (bool, error) {
	var frame uintptr
	if err := check(call(x.pool, 7, uintptr(unsafe.Pointer(&frame))), "无法取得视频帧"); err != nil {
		return false, err
	}
	if frame == 0 {
		return false, nil
	}
	defer release(&frame)
	defer closeObject(frame)
	var current size
	if err := check(call(frame, 8, uintptr(unsafe.Pointer(&current))), "视频帧尺寸无效"); err != nil {
		return false, err
	}
	if current != x.size {
		return false, errors.New("录制目标尺寸发生变化，已停止以避免录入错误区域")
	}
	var surface uintptr
	if err := check(call(frame, 6, uintptr(unsafe.Pointer(&surface))), "无法读取视频表面"); err != nil {
		return false, err
	}
	defer release(&surface)
	access, err := query(surface, &surfaceAccessID)
	if err != nil {
		return false, err
	}
	defer release(&access)
	var tex uintptr
	if err = check(call(access, 3, uintptr(unsafe.Pointer(&textureID)), uintptr(unsafe.Pointer(&tex))), "无法读取 GPU 视频纹理"); err != nil {
		return false, err
	}
	defer release(&tex)
	b := box{Left: uint32(x.r.Min.X), Top: uint32(x.r.Min.Y), Right: uint32(x.r.Max.X), Bottom: uint32(x.r.Max.Y), Back: 1}
	call(x.context, 46, x.staging, 0, 0, 0, 0, tex, 0, uintptr(unsafe.Pointer(&b)))
	var m mapped
	if err = check(call(x.context, 14, x.staging, 0, 1, 0, uintptr(unsafe.Pointer(&m))), "无法读取裁剪后的视频帧"); err != nil {
		return false, err
	}
	defer call(x.context, 15, x.staging, 0)
	w := x.r.Dx() * 4
	if m.Data == 0 || int(m.RowPitch) < w {
		return false, errors.New("GPU 视频步长无效")
	}
	for y := range x.r.Dy() {
		copy(x.pixels[y*w:(y+1)*w], unsafe.Slice((*byte)(ptr(m.Data+uintptr(y)*uintptr(m.RowPitch))), w))
	}
	return true, nil
}

func (x *capture) close() {
	closeObject(x.session)
	release(&x.session)
	closeObject(x.pool)
	release(&x.pool)
	release(&x.item)
	release(&x.staging)
	release(&x.winDevice)
	release(&x.context)
	release(&x.device)
	x.pixels = nil
}

func windowIdentity(hwnd uintptr) (uint32, uint64, error) {
	if ok, _, _ := isWindow.Call(hwnd); ok == 0 {
		return 0, 0, errors.New("窗口已关闭")
	}
	var pid uint32
	getWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0, errors.New("无法核验窗口身份")
	}
	defer windows.CloseHandle(h)
	var created, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exit, &kernel, &user) != nil {
		return 0, 0, errors.New("无法核验窗口创建时间")
	}
	return pid, uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}
func validateWindow(s recorder.Source) error {
	pid, created, err := windowIdentity(uintptr(s.Handle))
	if err != nil {
		return err
	}
	if pid != s.PID || created != s.Created {
		return errors.New("窗口身份已变化，请重新选择")
	}
	if minimized, _, _ := isIconic.Call(uintptr(s.Handle)); minimized != 0 {
		return errors.New("录制窗口已最小化")
	}
	return nil
}

func validateMonitor(s recorder.Source) error {
	var info struct {
		Size          uint32
		Monitor, Work struct{ Left, Top, Right, Bottom int32 }
		Flags         uint32
	}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := user.NewProc("GetMonitorInfoW").Call(uintptr(s.Handle), uintptr(unsafe.Pointer(&info)))
	if ok == 0 || int(info.Monitor.Right-info.Monitor.Left) != s.Width || int(info.Monitor.Bottom-info.Monitor.Top) != s.Height {
		return errors.New("录制显示器已断开或尺寸变化，请重新选择")
	}
	return nil
}

// WindowSource resolves the actual WGC texture size, not DPI-scaled UI bounds.
// The caller must initialize WinRT on its locked OS thread.
func WindowSource(hwnd uintptr) (recorder.Source, error) {
	pid, created, err := windowIdentity(hwnd)
	if err != nil {
		return recorder.Source{}, err
	}
	f, err := factory("Windows.Graphics.Capture.GraphicsCaptureItem", &itemInteropID)
	if err != nil {
		return recorder.Source{}, err
	}
	defer release(&f)
	var item uintptr
	if err = check(call(f, 3, hwnd, uintptr(unsafe.Pointer(&itemID)), uintptr(unsafe.Pointer(&item))), "无法读取窗口录制信息"); err != nil {
		return recorder.Source{}, err
	}
	defer release(&item)
	var z size
	if err = check(call(item, 7, uintptr(unsafe.Pointer(&z))), "无法读取窗口尺寸"); err != nil {
		return recorder.Source{}, err
	}
	return recorder.Source{Kind: "window", Handle: uint64(hwnd), PID: pid, Created: created, Width: int(z.W), Height: int(z.H)}, nil
}
