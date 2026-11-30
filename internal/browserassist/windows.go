//go:build windows

package browserassist

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var user32 = windows.NewLazySystemDLL("user32.dll")

func Supported() bool                      { return true }
func Inspect(hwnd uintptr) (Target, error) { return identity(hwnd) }
func identity(hwnd uintptr) (Target, error) {
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid)
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return Target{}, errors.New("无法识别目标浏览器进程")
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil {
		return Target{}, errors.New("无法读取浏览器进程名称")
	}
	var created, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exit, &kernel, &user) != nil {
		return Target{}, errors.New("无法读取浏览器进程身份")
	}
	var title [1024]uint16
	user32.NewProc("GetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	return Target{Handle: hwnd, PID: pid, Created: uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), Title: windows.UTF16ToString(title[:]), Process: strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:size])))}, nil
}
func List(ctx context.Context) ([]Target, error) {
	var out []Target
	callback := windows.NewCallback(func(hwnd, unused uintptr) uintptr {
		if ctx.Err() != nil {
			return 0
		}
		if !win.IsWindowVisible(win.HWND(hwnd)) {
			return 1
		}
		t, err := identity(hwnd)
		if err == nil && t.Title != "" && (t.Process == "chrome.exe" || t.Process == "msedge.exe") {
			out = append(out, t)
		}
		return 1
	})
	enumerationError := windows.EnumWindows(callback, nil)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if enumerationError != nil {
		return nil, errors.New("无法读取浏览器窗口列表")
	}
	return out, nil
}
func (d Driver) valid() bool {
	valid, _, _ := user32.NewProc("IsWindow").Call(d.Target.Handle)
	if valid == 0 {
		return false
	}
	v, err := identity(d.Target.Handle)
	return err == nil && v.PID == d.Target.PID && v.Created == d.Target.Created
}
func (d Driver) Ready() bool {
	return uintptr(windows.GetForegroundWindow()) == d.Target.Handle && d.valid()
}
func (d Driver) Prepare(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !d.valid() {
		return errors.New("目标浏览器已关闭或身份变化，请重新选择")
	}
	if win.IsIconic(win.HWND(d.Target.Handle)) {
		win.ShowWindow(win.HWND(d.Target.Handle), win.SW_RESTORE)
	}
	if !win.SetForegroundWindow(win.HWND(d.Target.Handle)) && !d.Ready() {
		return errors.New("系统未允许切换前台，请手动切回所选浏览器")
	}
	if !d.Ready() {
		return errors.New("目标浏览器不在前台")
	}
	return nil
}
func input(key, scan uint16, flags uint32) win.KEYBD_INPUT {
	return win.KEYBD_INPUT{Type: win.INPUT_KEYBOARD, Ki: win.KEYBDINPUT{WVk: key, WScan: scan, DwFlags: flags}}
}
func (d Driver) send(ctx context.Context, events []win.KEYBD_INPUT) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !d.Ready() {
		return errors.New("目标浏览器失去焦点，已停止输入")
	}
	for _, key := range []int32{win.VK_CONTROL, win.VK_SHIFT, win.VK_MENU, win.VK_LWIN, win.VK_RWIN} {
		state, _, _ := user32.NewProc("GetAsyncKeyState").Call(uintptr(key))
		if state&0x8000 != 0 {
			return errors.New("请释放 Ctrl / Shift / Alt / Windows 键后继续")
		}
	}
	if win.SendInput(uint32(len(events)), unsafe.Pointer(&events[0]), int32(unsafe.Sizeof(events[0]))) != uint32(len(events)) {
		cleanup := []win.KEYBD_INPUT{input(win.VK_CONTROL, 0, win.KEYEVENTF_KEYUP), input('L', 0, win.KEYEVENTF_KEYUP), input(win.VK_RETURN, 0, win.KEYEVENTF_KEYUP)}
		win.SendInput(uint32(len(cleanup)), unsafe.Pointer(&cleanup[0]), int32(unsafe.Sizeof(cleanup[0])))
		return errors.New("系统未完整接受输入，请检查目标窗口权限并重试")
	}
	return nil
}
func (d Driver) Navigate(ctx context.Context, address string) error {
	if len(address) == 0 || len(address) > 4096 {
		return errors.New("链接过长")
	}
	if err := d.send(ctx, []win.KEYBD_INPUT{input(win.VK_CONTROL, 0, 0), input('L', 0, 0), input('L', 0, win.KEYEVENTF_KEYUP), input(win.VK_CONTROL, 0, win.KEYEVENTF_KEYUP)}); err != nil {
		return err
	}
	pause := func() error {
		t := time.NewTimer(100 * time.Millisecond)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
	if err := pause(); err != nil {
		return err
	}
	var events []win.KEYBD_INPUT
	for _, c := range utf16.Encode([]rune(address)) {
		events = append(events, input(0, c, win.KEYEVENTF_UNICODE), input(0, c, win.KEYEVENTF_UNICODE|win.KEYEVENTF_KEYUP))
	}
	if err := d.send(ctx, events); err != nil {
		return err
	}
	if err := pause(); err != nil {
		return err
	}
	return d.send(ctx, []win.KEYBD_INPUT{input(win.VK_RETURN, 0, 0), input(win.VK_RETURN, 0, win.KEYEVENTF_KEYUP)})
}
