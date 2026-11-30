//go:build windows && amd64

// Package winrec owns the recording helper's Windows resources on locked threads.
package winrec

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func physicalDPI() (func(), error) {
	p := windows.NewLazySystemDLL("user32.dll").NewProc("SetThreadDpiAwarenessContext")
	if p.Find() != nil {
		return nil, errors.New("系统不支持录制所需的 DPI 模式")
	}
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 is the pseudo-handle -4.
	old, _, _ := p.Call(^uintptr(3))
	if old == 0 {
		return nil, errors.New("无法建立物理像素录制坐标")
	}
	return func() { p.Call(old) }, nil
}

type guid windows.GUID

func iid(s string) guid {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic("invalid static interface ID")
	}
	return guid(g)
}
func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }
func check(hr uintptr, operation string) error {
	if failed(hr) {
		return fmt.Errorf("%s (0x%08X)", operation, uint32(hr))
	}
	return nil
}
func ptr(v uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&v)) }

//go:uintptrescapes
func call(obj uintptr, method int, args ...uintptr) uintptr {
	v := *(*uintptr)(ptr(obj))
	fn := *(*uintptr)(ptr(v + uintptr(method)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}
func release(obj *uintptr) {
	if *obj != 0 {
		call(*obj, 2)
		*obj = 0
	}
}
func query(obj uintptr, id *guid) (uintptr, error) {
	var out uintptr
	err := check(call(obj, 0, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&out))), "无法取得系统接口")
	return out, err
}

var closeIID = iid("{30D5A829-7FA4-4026-83BB-D75BAE4EA99E}")

func closeObject(obj uintptr) {
	if obj == 0 {
		return
	}
	c, err := query(obj, &closeIID)
	if err == nil {
		call(c, 6)
		release(&c)
	}
}

var combase = windows.NewLazySystemDLL("combase.dll")
var roInitialize = combase.NewProc("RoInitialize")
var roUninitialize = combase.NewProc("RoUninitialize")
var createString = combase.NewProc("WindowsCreateString")
var deleteString = combase.NewProc("WindowsDeleteString")
var activationFactory = combase.NewProc("RoGetActivationFactory")

func factory(name string, id *guid) (uintptr, error) {
	s, err := windows.UTF16FromString(name)
	if err != nil {
		return 0, err
	}
	var str, out uintptr
	hr, _, _ := createString.Call(uintptr(unsafe.Pointer(&s[0])), uintptr(len(s)-1), uintptr(unsafe.Pointer(&str)))
	if err = check(hr, "无法创建 WinRT 类型名称"); err != nil {
		return 0, err
	}
	defer deleteString.Call(str)
	hr, _, _ = activationFactory.Call(str, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&out)))
	return out, check(hr, "系统不支持此录制接口")
}
