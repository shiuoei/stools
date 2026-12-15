//go:build windows && e2e

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/shiuoei/stools/internal/browserassist"
	"github.com/shiuoei/stools/internal/testfixture"
	"golang.org/x/sys/windows"
)

type nativeClient struct {
	conn net.Conn
	enc  *json.Encoder
	dec  *json.Decoder
	id   int
	t    *testing.T
	pid  uint32
}

func (c *nativeClient) call(method string, params any, out any) {
	c.t.Helper()
	c.id++
	_ = c.conn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := c.enc.Encode(map[string]any{"id": c.id, "method": method, "params": params}); err != nil {
		c.t.Fatal(err)
	}
	var response struct {
		Result json.RawMessage
		Error  *struct{ Code, Message string }
	}
	if err := c.dec.Decode(&response); err != nil {
		c.t.Fatal(err)
	}
	if response.Error != nil {
		c.t.Fatalf("%s: %s %s", method, response.Error.Code, response.Error.Message)
	}
	if out != nil {
		if err := json.Unmarshal(response.Result, out); err != nil {
			c.t.Fatal(err)
		}
	}
	if method == "act" || method == "input" {
		c.repaint()
	}
}

// MyGo v0.10 automation injects content events directly. A visible Windows
// surface also needs the normal native paint notification after those events.
func (c *nativeClient) repaint() {
	u := windows.NewLazySystemDLL("user32.dll")
	cb := syscall.NewCallback(func(hwnd, unused uintptr) uintptr {
		var pid uint32
		u.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == c.pid {
			u.NewProc("RedrawWindow").Call(hwnd, 0, 0, 0x185)
		}
		return 1
	})
	u.NewProc("EnumWindows").Call(cb, 0)
}

type nativeWindow struct {
	ID      int
	Title   string
	Visible bool
}
type nativeNode struct {
	ID, Label, Role, Value string
	Actions                []string
	Bounds                 struct{ X, Y, Width, Height float64 }
}

func (c *nativeClient) windows() []nativeWindow {
	var out struct{ Windows []nativeWindow }
	c.call("windows", nil, &out)
	return out.Windows
}
func (c *nativeClient) tree(win int) []nativeNode {
	var out struct{ Nodes []nativeNode }
	c.call("tree", map[string]any{"window": win}, &out)
	return out.Nodes
}
func (c *nativeClient) act(win int, label, action, text string) {
	c.t.Helper()
	var target nativeNode
	var stableSince time.Time
	waitNative(c.t, func() bool {
		for _, node := range c.tree(win) {
			if node.Label == label && slices.Contains(node.Actions, action) {
				// GridView resolves its columns against the actual content
				// width after its first layout. Wait for committed geometry
				// before injecting real mouse coordinates into the surface.
				if target.ID != node.ID || target.Bounds != node.Bounds {
					stableSince = time.Now()
				}
				target = node
				return time.Since(stableSince) >= 60*time.Millisecond
			}
		}
		return false
	})
	if action == "press" {
		x, y := target.Bounds.X+target.Bounds.Width/2, target.Bounds.Y+target.Bounds.Height/2
		c.pointer(win, 0x0201, x, y)
		c.pointer(win, 0x0202, x, y)
	} else {
		c.call("act", map[string]any{"window": win, "id": target.ID, "action": action, "text": text}, nil)
	}
}

func (c *nativeClient) surface(win int) uintptr {
	c.t.Helper()
	title := ""
	for _, w := range c.windows() {
		if w.ID == win {
			title = w.Title
		}
	}
	u := windows.NewLazySystemDLL("user32.dll")
	var root uintptr
	cb := syscall.NewCallback(func(hwnd, unused uintptr) uintptr {
		var pid uint32
		u.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid != c.pid {
			return 1
		}
		var text [256]uint16
		u.NewProc("GetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(&text[0])), 256)
		if windows.UTF16ToString(text[:]) == title {
			root = hwnd
			return 0
		}
		return 1
	})
	u.NewProc("EnumWindows").Call(cb, 0)
	class, _ := windows.UTF16PtrFromString("MyGoSurface")
	surface, _, _ := u.NewProc("FindWindowExW").Call(root, 0, uintptr(unsafe.Pointer(class)), 0)
	if root == 0 || surface == 0 {
		c.t.Fatal("native surface not found")
	}
	return surface
}
func (c *nativeClient) pointer(win int, message uintptr, x, y float64) {
	hwnd := c.surface(win)
	u := windows.NewLazySystemDLL("user32.dll")
	scale := 1.0
	packed := uintptr(uint32(uint16(int(x*scale))) | uint32(uint16(int(y*scale)))<<16)
	var buttons uintptr
	if message == 0x0201 || message == 0x0200 {
		buttons = 1
	}
	u.NewProc("PostMessageW").Call(hwnd, message, buttons, packed)
}
func (c *nativeClient) key(win int, key uintptr) {
	hwnd := c.surface(win)
	u := windows.NewLazySystemDLL("user32.dll")
	u.NewProc("PostMessageW").Call(hwnd, 0x0100, key, 0)
	u.NewProc("PostMessageW").Call(hwnd, 0x0101, key, 0)
}
func waitNative(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("native workflow did not reach expected state")
}

func verifyNativeUpdater(t *testing.T, client *nativeClient, mainID int, exe string) {
	t.Helper()
	before, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	beforeHash := sha256.Sum256(before)
	client.act(mainID, "关于", "press", "")
	client.act(mainID, "检查更新", "press", "")
	updateID := 0
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if w.Title == "软件更新" && w.Visible {
				updateID = w.ID
				return true
			}
		}
		return false
	})
	// A MyGoSurface confirms that the updater is a native UI window.
	client.surface(updateID)
	waitNative(t, func() bool {
		for _, node := range client.tree(updateID) {
			if strings.Contains(node.Label, "99.0.0") {
				return true
			}
		}
		return false
	})
	client.act(updateID, "安装更新", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(updateID) {
			if strings.Contains(node.Label, "not signed with the app's key") {
				return true
			}
		}
		return false
	})
	after, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(after) != beforeHash {
		t.Fatal("rejected update changed the running executable")
	}
	client.act(updateID, "好", "press", "")
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if w.ID == updateID && w.Visible {
				return false
			}
		}
		return true
	})
	t.Log("native Chinese updater rejected a foreign signature; executable unchanged")
}

func TestNativeCaptureWorkflow(t *testing.T) {
	testNativeWorkflow(t, "capture")
}

func TestNativeUpdaterWorkflow(t *testing.T) {
	testNativeWorkflow(t, "updater")
}

func TestNativeTrayWorkflow(t *testing.T) {
	testNativeWorkflow(t, "tray")
}

func TestNativeCutoutWorkflow(t *testing.T) {
	testNativeWorkflow(t, "cutout")
}

func testNativeWorkflow(t *testing.T, mode string) {
	if os.Getenv("STOOLS_NATIVE_E2E") != "1" {
		t.Skip("set STOOLS_NATIVE_E2E=1 with -tags e2e")
	}
	source := os.Getenv("STOOLS_BUILD_SOURCE")
	if source == "" {
		t.Fatal("run scripts/stools.ps1 native-smoke to stage the build inside build/releases")
	}
	root, err := filepath.Abs("../../build/releases/native-smoke")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, fmt.Sprintf("native-%d.sock", os.Getpid()))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	buildRoot := filepath.Join(root, "native-build")
	build := exec.CommandContext(ctx, "go", "tool", "mygo", "build", "-debug", "-platform", "windows/amd64", "-skip-installer", "-o", buildRoot)
	build.Dir = source
	build.Env = append(os.Environ(), "GOFLAGS=-tags=e2e")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("native test build: %v\n%s", err, out)
	}
	exe := filepath.Join(buildRoot, "windows-amd64", "STools.exe")
	cmd := exec.CommandContext(ctx, exe)
	// Suppress the helper's console without applying SW_HIDE to its native UI.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	dataDir := t.TempDir()
	cmd.Env = append(os.Environ(), "MYGO_AUTOMATION="+socket, "APPDATA="+dataDir, "LOCALAPPDATA="+dataDir, "TMP="+dataDir)
	if mode == "cutout" {
		cmd.Env = append(cmd.Env, "MYGO_ENV=production", "STOOLS_CUTOUT_DIR=")
	} else if mode == "updater" {
		// Keep automation while exercising packaged updater behavior. The SDK
		// deliberately disables updating in development mode.
		cmd.Env = append(cmd.Env, "MYGO_ENV=production", "STOOLS_TEST_UPDATER=1")
	} else if mode == "capture" {
		cmd.Env = append(cmd.Env, "STOOLS_TEST_BROWSER=1")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exit := make(chan error, 1)
	go func() { exit <- cmd.Wait() }()
	finished := false
	t.Cleanup(func() {
		if !finished {
			_ = cmd.Process.Kill()
			select {
			case <-exit:
			case <-time.After(2 * time.Second):
			}
		}
		if t.Failed() {
			t.Logf("native test process stderr: %s", stderr.String())
		}
		_ = os.Remove(socket)
	})
	var conn net.Conn
	waitNative(t, func() bool { conn, err = net.DialTimeout("unix", socket, 200*time.Millisecond); return err == nil })
	defer conn.Close()
	client := &nativeClient{conn: conn, enc: json.NewEncoder(conn), dec: json.NewDecoder(conn), t: t, pid: uint32(cmd.Process.Pid)}
	mainID := 0
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if w.Title == "STools" {
				mainID = w.ID
				return true
			}
		}
		return false
	})
	if mode == "updater" {
		verifyNativeUpdater(t, client, mainID, exe)
		return
	}
	if mode == "cutout" {
		verifyNativeCutout(t, client, mainID, dataDir)
		return
	}
	if mode == "tray" {
		verifyNativeTray(t, client, mainID, exe, cmd.Env)
		select {
		case err := <-exit:
			finished = true
			if err != nil {
				t.Fatalf("tray app exit: %v", err)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("tray app did not exit")
		}
		return
	}
	// All file operations below are confined to this test-created directory.
	customsDir := filepath.Join(dataDir, "customs-fixture")
	if err := os.Mkdir(customsDir, 0700); err != nil {
		t.Fatal(err)
	}
	customsCSV := filepath.Join(customsDir, "ids.csv")
	if err := os.WriteFile(customsCSV, []byte("标题\n编号\nAB1234567890123456\nCD1234567890123456\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(customsDir, "AB1234567890123456.pdf"), testfixture.PDF(), 0600); err != nil {
		t.Fatal(err)
	}
	client.act(mainID, "文档与办公", "press", "")
	client.act(mainID, "启动 报关单下载", "press", "")
	client.act(mainID, "报关单编号清单", "setValue", customsCSV)
	client.act(mainID, "报关单下载目录", "setValue", customsDir)
	client.act(mainID, "重新读取", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if node.Label == "AB1234567890123456" {
				return true
			}
		}
		return false
	})
	client.act(mainID, "开始处理", "press", "")
	floatID := 0
	browserID := 0
	waitNative(t, func() bool {
		for _, window := range client.windows() {
			if window.Title == "报关单下载进度" {
				floatID = window.ID
			}
			if window.Title == "STools Browser Test" {
				browserID = window.ID
			}
		}
		return floatID != 0 && browserID != 0
	})
	client.act(browserID, "激活测试地址栏", "press", "")
	user32Test := windows.NewLazySystemDLL("user32.dll")
	browserRoot, _, _ := user32Test.NewProc("GetAncestor").Call(client.surface(browserID), 2)
	var foregroundPID uint32
	foregroundWindow := uintptr(windows.GetForegroundWindow())
	user32Test.NewProc("GetWindowThreadProcessId").Call(foregroundWindow, uintptr(unsafe.Pointer(&foregroundPID)))
	if foregroundPID != client.pid {
		t.Log("Windows has not granted foreground permission to the isolated test browser")
	}
	waitNative(t, func() bool { return uintptr(windows.GetForegroundWindow()) == browserRoot })
	floatRoot, _, _ := user32Test.NewProc("GetAncestor").Call(client.surface(floatID), 2)
	style, _, _ := user32Test.NewProc("GetWindowLongW").Call(floatRoot, uintptr(^uint32(19))) // GWL_EXSTYLE=-20
	if style&0x08000000 == 0 {
		t.Fatal("floating window is activatable")
	}
	activation, _, _ := user32Test.NewProc("SendMessageW").Call(floatRoot, 0x0021, browserRoot, 0x02010001)
	if activation != 3 {
		t.Fatal("floating mouse activation did not preserve foreground")
	}
	client.act(floatID, "暂停", "press", "")
	if uintptr(windows.GetForegroundWindow()) != browserRoot {
		t.Fatal("floating pause stole browser focus")
	}
	target, err := browserassist.Inspect(browserRoot)
	if err != nil {
		t.Fatal(err)
	}
	driver := browserassist.Driver{Target: target}
	if err := driver.Prepare(ctx); err != nil {
		t.Fatal(err)
	}
	testURL := "https://example.test/customs/AB1234567890123456.pdf"
	if err := driver.Navigate(ctx, testURL); err != nil {
		t.Fatal(err)
	}
	client.repaint()
	waitNative(t, func() bool {
		for _, node := range client.tree(browserID) {
			if node.Label == "测试地址栏" && node.Value == testURL {
				return true
			}
		}
		return false
	})
	client.act(floatID, "停止", "press", "")
	waitNative(t, func() bool {
		for _, window := range client.windows() {
			if window.Title == "报关单下载进度" {
				return false
			}
		}
		return true
	})
	user32Test.NewProc("PostMessageW").Call(browserRoot, 0x0010, 0, 0)
	client.act(mainID, "返回工具中心", "press", "")
	// Port detection uses only a controlled loopback listener, never the LAN.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			c.Close()
		}
	}()
	_, testPort, _ := net.SplitHostPort(listener.Addr().String())
	client.act(mainID, "网络与连接", "press", "")
	client.act(mainID, "启动 端口检测", "press", "")
	client.act(mainID, "检测目标地址", "setValue", "127.0.0.1")
	client.act(mainID, "检测端口列表", "setValue", testPort)
	client.act(mainID, "开始检测", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if node.Label == listener.Addr().String() {
				return true
			}
		}
		return false
	})
	client.act(mainID, "本机端口", "press", "")
	client.act(mainID, "刷新一次", "press", "")
	client.act(mainID, "搜索本机端口", "setValue", testPort)
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if node.Label == listener.Addr().String() {
				return true
			}
		}
		return false
	})
	client.act(mainID, "本机监听地址", "setValue", listener.Addr().String())
	client.act(mainID, "按地址查看连接", "press", "")
	client.act(mainID, "自动刷新", "press", "")
	client.act(mainID, "停止刷新", "press", "")
	client.act(mainID, "返回工具中心", "press", "")
	groupDir := filepath.Join(dataDir, "group-fixture")
	if err := os.Mkdir(groupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"native-1.txt", "native-2.txt"} {
		if err := os.WriteFile(filepath.Join(groupDir, name), []byte("STools synthetic test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	client.act(mainID, "文件与目录", "press", "")
	client.act(mainID, "启动 文件分组", "press", "")
	client.act(mainID, "分组源目录", "setValue", groupDir)
	client.act(mainID, "每组文件数", "setValue", "1")
	client.act(mainID, "生成预览", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if strings.Contains(node.Label, "预览就绪 · 2 个文件") {
				return true
			}
		}
		return false
	})
	client.act(mainID, "开始分组", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if strings.Contains(node.Label, "成功 2") {
				return true
			}
		}
		return false
	})
	if data, err := os.ReadFile(filepath.Join(groupDir, "part_002", "native-2.txt")); err != nil || string(data) != "STools synthetic test" {
		_ = filepath.WalkDir(groupDir, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr == nil {
				rel, _ := filepath.Rel(groupDir, path)
				t.Log("synthetic grouping path:", rel)
			}
			return nil
		})
		for _, node := range client.tree(mainID) {
			if node.Label == "每组文件数" || strings.Contains(node.Label, "个文件") {
				t.Logf("group control: label=%s value=%s", node.Label, node.Value)
			}
		}
		t.Fatal("native grouping did not copy the expected file")
	}
	client.act(mainID, "更多操作", "press", "")
	client.act(mainID, "清空指定目录…", "press", "")
	client.act(mainID, "预览清空范围", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if node.Label == "清空预览就绪，请核对目录后确认" {
				return true
			}
		}
		return false
	})
	client.act(mainID, "清空确认文字", "setValue", "清空")
	client.act(mainID, "确认清空", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if strings.Contains(node.Label, "实际移除 4 个文件、2 个空目录") {
				return true
			}
		}
		return false
	})
	if entries, err := os.ReadDir(groupDir); err != nil || len(entries) != 0 {
		t.Fatal("native recycle did not preserve an empty root")
	}
	client.act(mainID, "返回工具中心", "press", "")
	client.act(mainID, "全部工具", "press", "")
	// Exercise the actual launcher and persist only an explicit preference.
	client.act(mainID, "收藏 JSON 格式化", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if node.Label == "收藏偏好已保存" || node.Value == "收藏偏好已保存" {
				return true
			}
		}
		return false
	})
	client.act(mainID, "我喜欢的", "press", "")
	client.act(mainID, "启动 JSON 格式化", "press", "")
	client.act(mainID, "全部工具", "press", "")
	client.act(mainID, "图像与屏幕", "press", "")
	client.act(mainID, "启动 截图与标注", "press", "")
	client.act(mainID, "区域截图", "press", "")
	overlayID := 0
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if strings.Contains(w.Title, "选择截图区域") {
				overlayID = w.ID
				return true
			}
		}
		return false
	})
	client.key(overlayID, 0x1b)
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if w.ID == overlayID {
				return false
			}
		}
		return true
	})
	client.act(mainID, "区域截图", "press", "")
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if strings.Contains(w.Title, "选择截图区域") {
				overlayID = w.ID
				return true
			}
		}
		return false
	})
	client.pointer(overlayID, 0x0201, 40, 80)
	client.pointer(overlayID, 0x0200, 140, 160)
	client.pointer(overlayID, 0x0202, 140, 160)
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if w.ID == overlayID && strings.Contains(w.Title, "截图快捷编辑") {
				return true
			}
		}
		return false
	})
	for _, w := range client.windows() {
		if w.ID == mainID && w.Visible {
			t.Fatal("main window returned before quick editing completed")
		}
	}
	waitNative(t, func() bool {
		for _, node := range client.tree(overlayID) {
			if node.Label == "截图状态" && strings.Contains(node.Value, "像素") {
				return true
			}
			if strings.Contains(node.Label, "像素 ·") {
				return true
			}
		}
		return false
	})
	client.act(overlayID, "矩形", "press", "")
	client.pointer(overlayID, 0x0201, 55, 95)
	client.pointer(overlayID, 0x0200, 115, 135)
	client.pointer(overlayID, 0x0202, 115, 135)
	waitNative(t, func() bool {
		for _, node := range client.tree(overlayID) {
			if strings.Contains(node.Label, "1 项标注") {
				return true
			}
		}
		return false
	})
	client.act(overlayID, "撤销", "press", "")
	client.act(overlayID, "取消截图", "press", "")
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if w.ID == mainID && w.Visible {
				return len(client.windows()) == 1
			}
		}
		return false
	})
	// Import a generated image for pin tests; no screenshot pixels are saved or emitted.
	img := image.NewNRGBA(image.Rect(0, 0, 160, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 160; x++ {
			img.SetNRGBA(x, y, color.NRGBA{240, 244, 250, 255})
		}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, img); err != nil {
		t.Fatal(err)
	}
	client.act(mainID, "Base64 图片", "setValue", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngData.Bytes()))
	client.act(mainID, "导入 Base64", "press", "")
	waitNative(t, func() bool {
		for _, node := range client.tree(mainID) {
			if strings.Contains(node.Label, "160 × 100") {
				return true
			}
		}
		return false
	})
	client.act(mainID, "置顶贴图", "press", "")
	pinID := 0
	waitNative(t, func() bool {
		for _, w := range client.windows() {
			if strings.Contains(w.Title, "置顶贴图") {
				pinID = w.ID
				return true
			}
		}
		return false
	})
	client.act(pinID, "关闭贴图", "press", "")
	waitNative(t, func() bool { return len(client.windows()) == 1 })
	client.act(mainID, "设置", "press", "")
	client.act(mainID, "退出应用", "press", "")
	// Close only this app's main window; hidden dispatch windows must stay alive
	// until MyGo finishes its shutdown callbacks.
	user32 := windows.NewLazySystemDLL("user32.dll")
	callback := syscall.NewCallback(func(hwnd, unused uintptr) uintptr {
		var pid uint32
		user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == uint32(cmd.Process.Pid) {
			var title [256]uint16
			user32.NewProc("GetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(&title[0])), 256)
			if windows.UTF16ToString(title[:]) == "STools" {
				user32.NewProc("PostMessageW").Call(hwnd, 0x0010, 0, 0)
			}
		}
		return 1
	})
	user32.NewProc("EnumWindows").Call(callback, 0)
	select {
	case err := <-exit:
		finished = true
		if err != nil {
			t.Fatalf("native helper exit: %v %s", err, stderr.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("native app did not exit cleanly")
	}
	settingsFiles, err := filepath.Glob(filepath.Join(dataDir, "*", "settings.json"))
	if err != nil || len(settingsFiles) != 1 {
		_ = filepath.WalkDir(dataDir, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr == nil {
				rel, _ := filepath.Rel(dataDir, path)
				t.Log("isolated native data:", rel)
			}
			return nil
		})
		t.Fatalf("native preferences were not saved: %v", err)
	}
	prefsJSON, err := os.ReadFile(settingsFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(prefsJSON, []byte("127.0.0.1")) {
		t.Fatal("network target was automatically persisted")
	}
	if bytes.Contains(prefsJSON, []byte("AB1234567890123456")) || bytes.Contains(prefsJSON, []byte("customs-fixture")) {
		t.Fatal("customs business input was automatically persisted")
	}
	var prefs struct{ Favorites []string }
	if err := json.Unmarshal(prefsJSON, &prefs); err != nil || len(prefs.Favorites) != 1 || prefs.Favorites[0] != "json.format" {
		t.Fatalf("native favorite did not survive shutdown: %v", err)
	}
}
