package app

import (
	"errors"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var customComctl = windows.NewLazySystemDLL("comctl32.dll")
var customSubclassProc uintptr

func init() {
	customSubclassProc = windows.NewCallback(customWindowSubclass)
}

func customProtectChildren(parent win.HWND) error {
	for child := win.GetWindow(parent, win.GW_CHILD); child != 0; child = win.GetWindow(child, win.GW_HWNDNEXT) {
		r, _, _ := customComctl.NewProc("SetWindowSubclass").Call(uintptr(child), customSubclassProc, 0x53544355, 1)
		if r == 0 {
			return errors.New("无法保护进度窗控件的前台焦点，请使用手动模式")
		}
		if err := customProtectChildren(child); err != nil {
			return err
		}
	}
	return nil
}
func customWindowSubclass(hwnd uintptr, msg uint32, wparam, lparam, id, data uintptr) uintptr {
	if msg == win.WM_MOUSEACTIVATE {
		return 3
	} // MA_NOACTIVATE: deliver the click without activation.
	if msg == win.WM_NCDESTROY {
		customComctl.NewProc("RemoveWindowSubclass").Call(hwnd, customSubclassCallback(), id)
	}
	// MyGo v0.10.0 explicitly calls SetFocus(surface) on pointer-down, even
	// for a WS_EX_NOACTIVATE parent. Temporarily block that Win32 focus call
	// while preserving MyGo's pointer dispatch and accessibility controls.
	// The style is restored synchronously before returning to the message loop.
	if data == 1 && (msg == win.WM_LBUTTONDOWN || msg == win.WM_LBUTTONDBLCLK ||
		msg == win.WM_RBUTTONDOWN || msg == win.WM_RBUTTONDBLCLK ||
		msg == win.WM_MBUTTONDOWN || msg == win.WM_MBUTTONDBLCLK || msg == 0x0246) {
		style := win.GetWindowLong(win.HWND(hwnd), win.GWL_STYLE)
		win.SetWindowLong(win.HWND(hwnd), win.GWL_STYLE, style|win.WS_DISABLED)
		defer win.SetWindowLong(win.HWND(hwnd), win.GWL_STYLE, style)
	}
	r, _, _ := customComctl.NewProc("DefSubclassProc").Call(hwnd, uintptr(msg), wparam, lparam)
	return r
}

func customSubclassCallback() uintptr { return customSubclassProc }
func customsNoActivate(hwnd uintptr) error {
	if hwnd == 0 {
		return errors.New("悬浮进度窗尚未创建")
	}
	style := win.GetWindowLong(win.HWND(hwnd), win.GWL_EXSTYLE)
	win.SetWindowLong(win.HWND(hwnd), win.GWL_EXSTYLE, style|win.WS_EX_NOACTIVATE)
	r, _, _ := customComctl.NewProc("SetWindowSubclass").Call(hwnd, customSubclassProc, 0x53544355, 0)
	if r == 0 {
		return errors.New("无法建立不抢焦点的进度窗，请使用手动模式")
	}
	return customProtectChildren(win.HWND(hwnd))
}
