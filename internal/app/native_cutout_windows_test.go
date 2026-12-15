//go:build windows && e2e

package app

import (
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Address only the common file dialog owned by the isolated test process.
func setCutoutDialog(t *testing.T, pid uint32, title, path string) {
	t.Helper()
	user := windows.NewLazySystemDLL("user32.dll")
	var dialog, edit uintptr
	findDialog := syscallCallback(func(h uintptr) bool {
		var owner uint32
		user.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&owner)))
		if owner != pid {
			return true
		}
		var caption [128]uint16
		user.NewProc("GetWindowTextW").Call(h, uintptr(unsafe.Pointer(&caption[0])), 128)
		if windows.UTF16ToString(caption[:]) == title {
			dialog = h
			return false
		}
		return true
	})
	findEdit := syscallCallback(func(h uintptr) bool {
		var class [64]uint16
		user.NewProc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&class[0])), 64)
		if windows.UTF16ToString(class[:]) == "Edit" {
			parent, _, _ := user.NewProc("GetParent").Call(h)
			user.NewProc("GetClassNameW").Call(parent, uintptr(unsafe.Pointer(&class[0])), 64)
			if windows.UTF16ToString(class[:]) == "ComboBox" {
				edit = h
				return false
			}
		}
		return true
	})
	waitNative(t, func() bool {
		user.NewProc("EnumWindows").Call(findDialog, 0)
		if dialog == 0 {
			return false
		}
		user.NewProc("EnumChildWindows").Call(dialog, findEdit, 0)
		return edit != 0
	})
	time.Sleep(250 * time.Millisecond)
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		t.Fatal(e)
	}
	result, _, _ := user.NewProc("SendMessageW").Call(edit, 0x000c, 0, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
	if result == 0 {
		t.Fatal("could not set isolated file name")
	}
	user.NewProc("PostMessageW").Call(dialog, 0x0111, 1, 0)
	waitNative(t, func() bool { ok, _, _ := user.NewProc("IsWindow").Call(dialog); return ok == 0 })
}

func syscallCallback(fn func(uintptr) bool) uintptr {
	return windows.NewCallback(func(h, unused uintptr) uintptr {
		if fn(h) {
			return 1
		}
		return 0
	})
}

func verifyNativeCutout(t *testing.T, c *nativeClient, win int, root string) {
	t.Helper()
	src := image.NewNRGBA(image.Rect(0, 0, 320, 320))
	for y := range 320 {
		for x := range 320 {
			col := color.NRGBA{R: 240, G: 240, B: 240, A: 255}
			if (x-160)*(x-160)+(y-160)*(y-160) < 100*100 {
				col = color.NRGBA{R: 245, G: 88, A: 255}
			}
			src.SetNRGBA(x, y, col)
		}
	}
	path := filepath.Join(root, "input.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, src)
	if e := f.Close(); err != nil || e != nil {
		t.Fatal("fixture failed")
	}
	bundle, err := filepath.Abs("../../build/releases/_helpers/cutout-u2netp.zip")
	if err != nil {
		t.Fatal(err)
	}
	waitLabel := func(label string) {
		t.Helper()
		waitNative(t, func() bool {
			for _, node := range c.tree(win) {
				if strings.Contains(node.Label, label) {
					return true
				}
			}
			return false
		})
	}
	c.act(win, "图像与屏幕", "press", "")
	c.act(win, "启动 图片去背景", "press", "")
	c.act(win, "选择图片", "press", "")
	setCutoutDialog(t, c.pid, "选择图片", path)
	waitLabel("图片已载入")
	c.act(win, "去背景", "press", "")
	waitLabel("首次使用需安装")
	c.act(win, "导入离线包", "press", "")
	setCutoutDialog(t, c.pid, "导入离线抠图组件", bundle)
	waitLabel("处理完成")
	c.act(win, "另存为 PNG", "press", "")
	dest := filepath.Join(root, "output.png")
	setCutoutDialog(t, c.pid, "另存为 PNG", dest)
	waitLabel("PNG 已保存")
	out, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	img, err := png.Decode(out)
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != src.Bounds() {
		t.Fatal("export size changed")
	}
	_, _, _, fg := img.At(160, 160).RGBA()
	_, _, _, bg := img.At(0, 0).RGBA()
	if fg < 50000 || bg > 10000 {
		t.Fatal("foreground/background not preserved")
	}
	c.act(win, "100%", "press", "")
	c.act(win, "应用颜色", "press", "")
	waitLabel("处理完成")
	c.act(win, "另存为 JPEG", "press", "")
	jpegPath := filepath.Join(root, "output.jpg")
	setCutoutDialog(t, c.pid, "另存为 JPEG", jpegPath)
	waitLabel("JPEG 已保存")
	file, e := os.Open(jpegPath)
	if e != nil {
		t.Fatal("missing jpeg")
	}
	photo, e := jpeg.Decode(file)
	file.Close()
	if e != nil || photo.Bounds() != src.Bounds() {
		t.Fatal("invalid jpeg")
	}
	sample := color.NRGBAModel.Convert(photo.At(0, 0)).(color.NRGBA)
	if sample.R < 53 || sample.R > 61 || sample.G < 116 || sample.G > 124 || sample.B < 208 || sample.B > 216 {
		t.Fatal("wrong custom background")
	}
	c.act(win, "清空", "press", "")
	c.act(win, "选择图片", "press", "")
	setCutoutDialog(t, c.pid, "选择图片", path)
	waitLabel("图片已载入")
	c.act(win, "去背景", "press", "")
	waitLabel("处理完成")

	c.act(win, "组件管理", "press", "")
	waitLabel("已校验，可离线使用")
	c.act(win, "校验", "press", "")
	waitLabel("校验与推理自检通过")
	c.act(win, "导入离线包", "press", "")
	setCutoutDialog(t, c.pid, "导入离线抠图组件", bundle)
	waitLabel("已安装 2 份")
	c.act(win, "回退", "press", "")
	waitLabel("已切换到上次安装的副本")
	c.act(win, "移除", "press", "")
	c.act(win, "保留", "press", "")
	c.act(win, "移除", "press", "")
	c.act(win, "确认移除", "press", "")
	waitLabel("已移除缓存中的组件和下载片段")
	waitLabel("尚未安装")
	c.act(win, "返回图片", "press", "")
	c.act(win, "透明", "press", "")
}
