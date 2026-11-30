package screen

import (
	"context"
	"errors"
	"github.com/kbinani/screenshot"
	"golang.org/x/sys/windows"
	"image"
	"unsafe"
)

func capture(ctx context.Context, target Target) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// MyGo uses logical display coordinates. Resolve HMONITOR to physical pixels
	// to avoid cropping the wrong monitor on mixed-DPI desktops.
	type rect struct{ Left, Top, Right, Bottom int32 }
	info := struct {
		Size          uint32
		Monitor, Work rect
		Flags         uint32
	}{}
	info.Size = uint32(unsafe.Sizeof(info))
	proc := windows.NewLazySystemDLL("user32.dll").NewProc("GetMonitorInfoW")
	ok, _, _ := proc.Call(uintptr(target.ID), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return nil, errors.New("无法读取显示器信息，请重新选择屏幕")
	}
	r := image.Rect(int(info.Monitor.Left), int(info.Monitor.Top), int(info.Monitor.Right), int(info.Monitor.Bottom))
	if r.Empty() || int64(r.Dx())*int64(r.Dy()) > 24_000_000 {
		return nil, errors.New("显示器尺寸无效或超过 2400 万像素")
	}
	img, err := screenshot.CaptureRect(r)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return img, nil
}
