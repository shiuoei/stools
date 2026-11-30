//go:build windows && amd64

package winrec

import (
	"errors"
	"image"
	"time"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

var keyState = user.NewProc("GetAsyncKeyState")
var cursorPosition = user.NewProc("GetCursorPos")
var foregroundWindow = user.NewProc("GetForegroundWindow")
var getWindowRect = user.NewProc("GetWindowRect")
var dwmBounds = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")

var demonstrationKeys = func() []uint32 {
	keys := []uint32{8, 9, 13, 27, 32, 33, 34, 35, 36, 37, 38, 39, 40, 45, 46}
	for key := uint32('0'); key <= '9'; key++ {
		keys = append(keys, key)
	}
	for key := uint32('A'); key <= 'Z'; key++ {
		keys = append(keys, key)
	}
	for key := uint32(0x70); key <= 0x87; key++ {
		keys = append(keys, key)
	}
	return keys
}()

// Poll high bits only: the low "pressed since last query" bit is unreliable.
// Key polling is opt-in, excludes plain typing and runs only during capture.
type inputEffects struct {
	config      recorder.Config
	down        [256]bool
	initialized bool
	state       recorder.Effects
	excludePID  uint32
}

func (s *inputEffects) sourceBounds() (image.Rectangle, error) {
	var rect struct{ Left, Top, Right, Bottom int32 }
	if s.config.Source.Kind == "monitor" {
		var info struct {
			Size          uint32
			Monitor, Work struct{ Left, Top, Right, Bottom int32 }
			Flags         uint32
		}
		info.Size = uint32(unsafe.Sizeof(info))
		ok, _, _ := user.NewProc("GetMonitorInfoW").Call(uintptr(s.config.Source.Handle), uintptr(unsafe.Pointer(&info)))
		if ok == 0 {
			return image.Rectangle{}, errors.New("无法读取演示效果的显示器坐标")
		}
		rect = info.Monitor
	} else {
		hr, _, _ := dwmBounds.Call(uintptr(s.config.Source.Handle), 9, uintptr(unsafe.Pointer(&rect)), uintptr(unsafe.Sizeof(rect)))
		if failed(hr) {
			return image.Rectangle{}, errors.New("无法读取演示效果的窗口坐标")
		}
	}
	r := image.Rect(int(rect.Left), int(rect.Top), int(rect.Right), int(rect.Bottom))
	if r.Dx() != s.config.Source.Width || r.Dy() != s.config.Source.Height {
		return image.Rectangle{}, errors.New("演示效果坐标与录制尺寸不一致，请重新选择录制源")
	}
	return r, nil
}

func (s *inputEffects) poll(at time.Duration, crop image.Rectangle) error {
	if !s.config.ClickEffects && !s.config.KeyEffects {
		return nil
	}
	var bounds image.Rectangle
	if s.config.ClickEffects || s.config.KeyEffects {
		var err error
		bounds, err = s.sourceBounds()
		if err != nil {
			return err
		}
	}
	if s.config.ClickEffects {
		var point struct{ X, Y int32 }
		ok, _, _ := cursorPosition.Call(uintptr(unsafe.Pointer(&point)))
		packed := uint64(uint32(point.X)) | uint64(uint32(point.Y))<<32
		hit, _, _ := user.NewProc("WindowFromPoint").Call(uintptr(packed))
		root, _, _ := user.NewProc("GetAncestor").Call(hit, 2)
		var pid uint32
		getWindowPID.Call(root, uintptr(unsafe.Pointer(&pid)))
		allowed := ok != 0 && (s.excludePID == 0 || pid != s.excludePID) && (s.config.Source.Kind != "window" || root == uintptr(s.config.Source.Handle))
		swapped, _, _ := user.NewProc("GetSystemMetrics").Call(23)
		for i, key := range []uint32{1, 2} {
			value, _, _ := keyState.Call(uintptr(key))
			down := value&0x8000 != 0
			p := image.Pt(int(point.X)-bounds.Min.X, int(point.Y)-bounds.Min.Y)
			if allowed && s.initialized && down && !s.down[key] && p.In(crop) {
				s.state.Click(p.Sub(crop.Min), (i == 1) != (swapped != 0), at)
			}
			s.down[key] = down
		}
	}
	if s.config.KeyEffects {
		mods := 0
		for _, m := range []struct {
			key uintptr
			bit int
		}{{0x11, recorder.ModControl}, {0x10, recorder.ModShift}, {0x12, recorder.ModAlt}, {0x5b, recorder.ModWindows}, {0x5c, recorder.ModWindows}} {
			value, _, _ := keyState.Call(m.key)
			if value&0x8000 != 0 {
				mods |= m.bit
			}
		}
		foreground, _, _ := foregroundWindow.Call()
		var pid uint32
		getWindowPID.Call(foreground, uintptr(unsafe.Pointer(&pid)))
		allowed := s.config.Source.Kind != "window" || foreground == uintptr(s.config.Source.Handle)
		if s.config.Source.Kind == "monitor" {
			var r struct{ Left, Top, Right, Bottom int32 }
			ok, _, _ := getWindowRect.Call(foreground, uintptr(unsafe.Pointer(&r)))
			foregroundBounds := image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
			allowed = ok != 0 && !foregroundBounds.Intersect(crop.Add(bounds.Min)).Empty()
		}
		allowed = allowed && (s.excludePID == 0 || pid != s.excludePID)
		for _, key := range demonstrationKeys {
			// Do not sample letter/number keys without a shortcut modifier.
			if mods&(recorder.ModControl|recorder.ModAlt|recorder.ModWindows) == 0 && (key < 0x70 || key > 0x87) {
				s.down[key] = false
				continue
			}
			value, _, _ := keyState.Call(uintptr(key))
			down := value&0x8000 != 0
			if allowed && s.initialized && down && !s.down[key] {
				s.state.Key(mods, key, at)
			}
			s.down[key] = down
		}
	}
	s.initialized = true
	return nil
}
