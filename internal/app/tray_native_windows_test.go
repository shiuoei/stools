//go:build windows && e2e

package app

import (
	"context"
	"hash/fnv"
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// nativeClassWindow only enumerates windows in the test-owned child process.
func nativeClassWindow(pid uint32, class string) uintptr {
	u := windows.NewLazySystemDLL("user32.dll")
	var found uintptr
	callback := syscall.NewCallback(func(hwnd, unused uintptr) uintptr {
		var owner uint32
		u.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&owner)))
		var name [128]uint16
		u.NewProc("GetClassNameW").Call(hwnd, uintptr(unsafe.Pointer(&name[0])), 128)
		if owner == pid && windows.UTF16ToString(name[:]) == class {
			found = hwnd
			return 0
		}
		return 1
	})
	u.NewProc("EnumWindows").Call(callback, 0)
	return found
}

func verifyNativeTray(t *testing.T, c *nativeClient, mainID int, exe string, env []string) {
	t.Helper()
	u := windows.NewLazySystemDLL("user32.dll")
	app := nativeClassWindow(c.pid, "MyGoApp")
	if app == 0 {
		t.Fatal("test application's dispatcher not found")
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte("main"))
	iconID := h.Sum32() | 1<<31
	ident := struct {
		Size uint32
		Wnd  uintptr
		ID   uint32
		GUID windows.GUID
	}{Wnd: app, ID: iconID}
	ident.Size = uint32(unsafe.Sizeof(ident))
	var rect struct{ Left, Top, Right, Bottom int32 }
	probe := windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconGetRect")
	t.Log("waiting for initial tray icon")
	waitNative(t, func() bool {
		hr, _, _ := probe.Call(uintptr(unsafe.Pointer(&ident)), uintptr(unsafe.Pointer(&rect)))
		return int32(hr) >= 0 && rect.Right > rect.Left && rect.Bottom > rect.Top
	})
	// Reproduce Explorer losing this test-owned icon, then send its normal
	// rebuild notification only to this child's dispatcher. Do not restart or
	// send messages to the user's Explorer process.
	icon := win.NOTIFYICONDATA{HWnd: win.HWND(app), UID: iconID}
	icon.CbSize = uint32(unsafe.Sizeof(icon))
	if !win.Shell_NotifyIcon(win.NIM_DELETE, &icon) {
		t.Fatal("could not remove test-owned icon")
	}
	messageName, _ := windows.UTF16PtrFromString("TaskbarCreated")
	rebuilt, _, _ := u.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(messageName)))
	u.NewProc("PostMessageW").Call(app, rebuilt, 0, 0)
	t.Log("waiting for rebuilt tray icon")
	waitNative(t, func() bool {
		hr, _, _ := probe.Call(uintptr(unsafe.Pointer(&ident)), uintptr(unsafe.Pointer(&rect)))
		return int32(hr) >= 0 && rect.Right > rect.Left
	})
	visible := func() bool {
		windows := c.windows()
		if len(windows) != 1 || windows[0].ID != mainID {
			t.Fatal("tray operation created or destroyed a window")
		}
		return windows[0].Visible
	}
	root, _, _ := u.NewProc("GetAncestor").Call(c.surface(mainID), 2)
	leftClick := func() { u.NewProc("PostMessageW").Call(app, 0x8003, uintptr(iconID), 0x0202) }
	t.Log("checking hide and restore cycles")
	for range 20 {
		u.NewProc("PostMessageW").Call(root, 0x0010, 0, 0)
		waitNative(t, func() bool { return !visible() })
		leftClick()
		waitNative(t, visible)
	}
	// A minimized main window must be restored as well as shown.
	u.NewProc("ShowWindow").Call(root, 6)
	leftClick()
	waitNative(t, func() bool { iconic, _, _ := u.NewProc("IsIconic").Call(root); return iconic == 0 && visible() })
	u.NewProc("PostMessageW").Call(root, 0x0010, 0, 0)
	waitNative(t, func() bool { return !visible() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	second := exec.CommandContext(ctx, exe)
	second.Env = env
	second.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if err := second.Run(); err != nil {
		t.Fatalf("second instance: %v", err)
	}
	waitNative(t, visible)
	// Exercise the real native tray menu, including a nested menu event loop.
	t.Log("checking native menu")
	u.NewProc("PostMessageW").Call(app, 0x8003, uintptr(iconID), 0x0205)
	var menuWindow uintptr
	waitNative(t, func() bool { menuWindow = nativeClassWindow(c.pid, "#32768"); return menuWindow != 0 })
	menu, _, _ := u.NewProc("SendMessageW").Call(menuWindow, 0x01E1, 0, 0) // MN_GETHMENU
	count, _, _ := u.NewProc("GetMenuItemCount").Call(menu)
	if count != 8 {
		t.Fatalf("tray menu items: %d", count)
	}
	for index, expected := range map[int]string{0: "打开 STools", 1: "区域截图", 2: "屏幕录制…", 4: "设置…", 5: "检查更新…", 7: "退出 STools"} {
		var label [128]uint16
		u.NewProc("GetMenuStringW").Call(menu, uintptr(index), uintptr(unsafe.Pointer(&label[0])), 128, 0x0400)
		if windows.UTF16ToString(label[:]) != expected {
			t.Fatalf("tray menu %d: %q", index, windows.UTF16ToString(label[:]))
		}
	}
	u.NewProc("PostMessageW").Call(app, 0x001F, 0, 0) // WM_CANCELMODE, only the test-owned menu
	waitNative(t, func() bool { return nativeClassWindow(c.pid, "#32768") == 0 })
	checkCapture := func(wantVisible, wantMinimized bool) {
		t.Helper()
		checkState := func() {
			t.Helper()
			shown, _, _ := u.NewProc("IsWindowVisible").Call(root)
			iconic, _, _ := u.NewProc("IsIconic").Call(root)
			if (shown != 0) != wantVisible || (iconic != 0) != wantMinimized {
				t.Fatalf("capture changed main window state: visible=%d minimized=%d", shown, iconic)
			}
		}
		chooseNativeTrayItem(t, c.pid, app, iconID, 1)
		selection := 0
		waitNative(t, func() bool {
			for _, w := range c.windows() {
				if w.Title == "STools · 选择截图区域" && w.Visible {
					selection = w.ID
					return true
				}
			}
			return false
		})
		checkState()
		c.key(selection, 0x1B)
		waitNative(t, func() bool { return len(c.windows()) == 1 })
		checkState()
	}
	checkCapture(true, false)
	u.NewProc("ShowWindow").Call(root, 6)
	checkCapture(true, true)
	leftClick()
	waitNative(t, func() bool { iconic, _, _ := u.NewProc("IsIconic").Call(root); return iconic == 0 && visible() })
	u.NewProc("PostMessageW").Call(root, 0x0010, 0, 0)
	waitNative(t, func() bool { return !visible() })
	checkCapture(false, false)
	chooseNativeTrayItem(t, c.pid, app, iconID, 7)
	t.Log("native tray: positive presence, 20 hide/restore cycles, minimize restore, second instance, native menu, visible/minimized/hidden capture cancellation and tray exit")
}

func chooseNativeTrayItem(t *testing.T, pid uint32, app uintptr, iconID uint32, index int) {
	t.Helper()
	u := windows.NewLazySystemDLL("user32.dll")
	u.NewProc("PostMessageW").Call(app, 0x8003, uintptr(iconID), 0x0205)
	var menuWindow uintptr
	waitNative(t, func() bool { menuWindow = nativeClassWindow(pid, "#32768"); return menuWindow != 0 })
	menu, _, _ := u.NewProc("SendMessageW").Call(menuWindow, 0x01E1, 0, 0)
	command, _, _ := u.NewProc("GetMenuItemID").Call(menu, uintptr(index))
	root := nativeClassWindow(pid, "MyGoWindow")
	if root == 0 || command == 0 || uint32(command) == ^uint32(0) {
		t.Fatal("native tray menu command not found")
	}
	// Dispatch the actual command of the live native menu through WM_COMMAND.
	// Synthetic pointer messages do not move the system cursor, so Win32's
	// modal menu loop cannot reliably select by them. Avoid global input.
	u.NewProc("SendMessageW").Call(root, 0x0111, command, 0)
	u.NewProc("PostMessageW").Call(app, 0x001F, 0, 0)
}
