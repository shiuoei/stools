//go:build windows && amd64

package winrec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

type enumeration struct {
	ctx     context.Context
	sources []recorder.Source
}

var enumMu sync.Mutex
var activeEnumeration atomic.Pointer[enumeration]

// Fixed callbacks: syscall.NewCallback entries cannot be freed or created on
// every refresh. EnumWindows/EnumDisplayMonitors invoke these synchronously.
var monitorCallback = windows.NewCallback(func(monitor, dc, rect, data uintptr) uintptr {
	e := activeEnumeration.Load()
	if e == nil || e.ctx.Err() != nil || len(e.sources) >= 128 {
		return 0
	}
	var info struct {
		Size          uint32
		Monitor, Work struct{ Left, Top, Right, Bottom int32 }
		Flags         uint32
	}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := user.NewProc("GetMonitorInfoW").Call(monitor, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return 1
	}
	w, h := int(info.Monitor.Right-info.Monitor.Left), int(info.Monitor.Bottom-info.Monitor.Top)
	e.sources = append(e.sources, recorder.Source{Kind: "monitor", Handle: uint64(monitor), Name: fmt.Sprintf("显示器 %d · %d×%d", len(e.sources)+1, w, h), Width: w, Height: h})
	return 1
})
var windowCallback = windows.NewCallback(func(hwnd, data uintptr) uintptr {
	e := activeEnumeration.Load()
	if e == nil || e.ctx.Err() != nil || len(e.sources) >= 128 {
		return 0
	}
	if visible, _, _ := user.NewProc("IsWindowVisible").Call(hwnd); visible == 0 {
		return 1
	}
	if minimized, _, _ := isIconic.Call(hwnd); minimized != 0 {
		return 1
	}
	var pid uint32
	getWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == uint32(os.Getpid()) {
		return 1
	}
	var text [512]uint16
	n, _, _ := user.NewProc("GetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)))
	if n == 0 {
		return 1
	}
	var cloaked uint32
	windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute").Call(hwnd, 14, uintptr(unsafe.Pointer(&cloaked)), 4)
	if cloaked != 0 {
		return 1
	}
	s, err := WindowSource(hwnd)
	if err != nil || s.Width < 2 || s.Height < 2 {
		return 1
	}
	s.Name = windows.UTF16ToString(text[:])
	e.sources = append(e.sources, s)
	return 1
})

func Supported() bool { return true }

func Sources(ctx context.Context, windowsOnly bool) ([]recorder.Source, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	enumMu.Lock()
	defer enumMu.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restoreDPI, err := physicalDPI()
	if err != nil {
		return nil, err
	}
	defer restoreDPI()
	if roInitialize.Find() != nil {
		return nil, errors.New("系统不支持屏幕录制")
	}
	hr, _, _ := roInitialize.Call(1)
	if err := check(hr, "无法初始化录制源查询"); err != nil {
		return nil, err
	}
	defer roUninitialize.Call()
	e := &enumeration{ctx: ctx}
	activeEnumeration.Store(e)
	defer activeEnumeration.Store(nil)
	if windowsOnly {
		user.NewProc("EnumWindows").Call(windowCallback, 0)
	} else {
		user.NewProc("EnumDisplayMonitors").Call(0, 0, monitorCallback, 0)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return e.sources, nil
}
