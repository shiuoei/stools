package desktop

import (
	"context"
	"image/png"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/settings"
	"github.com/shiuoei/stools/internal/task"
	"github.com/shiuoei/stools/internal/tool"
	"github.com/shiuoei/stools/internal/tool/jsonfmt"
)

func fixture(t *testing.T) (*Shell, chan func()) {
	t.Helper()
	r, err := tool.NewRegistry(jsonfmt.Tool{})
	if err != nil {
		t.Fatal(err)
	}
	runner := &task.Runner{}
	queue := make(chan func(), 8)
	s := New(Dependencies{
		Registry: r, Catalog: tool.Entries(r), Runner: runner, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Preferences: settings.Default(), Version: "0.5.0",
		Dispatch:        func(fn func()) { queue <- fn },
		SavePreferences: func(_ settings.Preferences, done func(error)) { done(nil) },
		OpenPath:        func(string) error { return nil },
		Startup: &StartupActions{
			Read: func(_ context.Context, done func(bool, error)) { done(false, nil) },
			Set:  func(_ context.Context, enabled bool, done func(bool, error)) { done(enabled, nil) },
		},
		Updates: &UpdateActions{
			Check: func() {},
			Snapshot: func() UpdateSnapshot {
				return UpdateSnapshot{Packaged: true, Enabled: true, AutomaticChecks: true, AvailableVersion: "0.8.0", LastCheck: time.Date(2026, 12, 5, 12, 30, 0, 0, time.Local)}
			},
			SetAutomaticChecks: func(bool) {},
			OpenURL:            func(string) error { return nil },
		},
	})
	t.Cleanup(func() { s.Close(); runner.Wait() })
	return s, queue
}

func click(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Click(name); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowAndClipboard(t *testing.T) {
	s, queue := fixture(t)
	tt := ui.NewTester(s.View, 1280, 760)
	click(t, tt, "启动 JSON 格式化")
	click(t, tt, "工具输入")
	tt.Type(`{"value":9007199254740993}`)
	click(t, tt, "运行工具")
	select {
	case fn := <-queue:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("missing result")
	}
	tt.Frame()
	if !strings.Contains(s.output, "9007199254740993") || s.busy || s.failed {
		t.Fatalf("state: %q %q", s.output, s.status)
	}
	click(t, tt, "复制结果")
	if tt.Clipboard() != s.output {
		t.Fatal("clipboard mismatch")
	}
	click(t, tt, "清空内容")
	if s.input != "" || s.output != "" {
		t.Fatal("clear did not reset content")
	}
	click(t, tt, "设置")
	click(t, tt, "深色")
	if s.prefs.Theme != "dark" {
		t.Fatal("theme preference not changed")
	}
	click(t, tt, "跟随系统")
	tt.SetDark(true)
	if !s.dark {
		t.Fatal("system theme not followed")
	}
	tt.SetDark(false)
	if s.dark {
		t.Fatal("system light theme not followed")
	}
	click(t, tt, "全部工具")
	click(t, tt, "搜索工具")
	tt.Type("no such tool")
	if !tt.HasText("没有匹配的工具") {
		t.Fatal("missing search empty state")
	}
	click(t, tt, "清空搜索")
	click(t, tt, "启动 JSON 格式化")
	tt.Frame()
}

func TestLateResultAfterCloseIsIgnored(t *testing.T) {
	s, queue := fixture(t)
	s.selected, s.input = "json.format", "{}"
	s.run()
	s.Close()
	select {
	case fn := <-queue:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("missing result")
	}
	if s.output != "" {
		t.Fatal("closed shell accepted result")
	}
}

func TestJSONWorkspaceActions(t *testing.T) {
	s, queue := fixture(t)
	s.page, s.selected = "workspace", "json.format"
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "示例")
	if !strings.Contains(s.input, "9007199254740993") {
		t.Fatal("example missing")
	}
	wait := func() {
		t.Helper()
		select {
		case fn := <-queue:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("missing result")
		}
		tt.Frame()
		if s.failed {
			t.Fatal(s.status)
		}
	}
	click(t, tt, "压缩")
	wait()
	compact := s.output
	if strings.Contains(compact, "\n") {
		t.Fatal("not compact")
	}
	click(t, tt, "复制结果")
	click(t, tt, "清空内容")
	click(t, tt, "粘贴")
	if s.input != compact {
		t.Fatal("paste mismatch")
	}
	click(t, tt, "转义")
	wait()
	click(t, tt, "用作输入")
	click(t, tt, "反转义")
	wait()
	if s.output != compact {
		t.Fatal("round trip mismatch")
	}
	click(t, tt, "用作输入")
	click(t, tt, "按键名排序")
	click(t, tt, "运行工具")
	wait()
	if !strings.HasPrefix(s.output, "{\n  \"enabled\"") {
		t.Fatalf("not sorted: %q", s.output)
	}
	click(t, tt, "校验")
	wait()
	if s.output != "JSON 校验通过" {
		t.Fatal("missing validation")
	}
	// Late completion must not publish a result for a changed input snapshot.
	s.run()
	s.input = "[]"
	select {
	case fn := <-queue:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("missing result")
	}
	if s.output != "" {
		t.Fatal("accepted stale result")
	}
}

func TestPreview(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, size := range []struct{ w, h float32 }{{1280, 760}, {1100, 680}} {
			for _, page := range []string{"tools", "workspace", "settings", "about"} {
				t.Run(theme+"/"+page+"/"+strconv.Itoa(int(size.w))+"x"+strconv.Itoa(int(size.h)), func(t *testing.T) {
					s, _ := fixture(t)
					s.prefs.Theme, s.page, s.selected = theme, page, "json.format"
					if page == "tools" {
						s.d.Capture = previewCaptureActions(t)
					}
					if page == "workspace" {
						s.input = `{"name":"STools","ready":true}`
					}
					if page == "settings" {
						s.RefreshStartup()
					}
					tt := ui.NewTester(s.View, int(size.w), int(size.h))
					for _, a := range tt.AccessAll() {
						if a.Role == ui.RoleButton && a.Name == "" {
							t.Fatal("unnamed button")
						}
						if a.Role != ui.RoleButton && a.Role != ui.RoleSwitch && a.Role != ui.RoleCheckBox {
							continue
						}
						b := a.Bounds
						if b.W <= 0 || b.H <= 0 || b.X < 0 || b.Y < 0 || b.X+b.W > size.w+1 || b.Y+b.H > size.h+1 {
							t.Errorf("control outside viewport: %s %+v", a.Name, b)
						}
					}
					if page == "workspace" {
						left, lok := tt.Find("工具输入")
						right, rok := tt.Find("工具结果")
						if !lok || !rok || math.Abs(float64(left.Y-right.Y)) > 1 || math.Abs(float64(left.H-right.H)) > 1 || left.H < 200 || right.H < 200 {
							t.Fatalf("editor geometry: %+v %+v", left, right)
						}
					}
					if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" && size.w == 1280 {
						if err := os.MkdirAll(dir, 0o755); err != nil {
							t.Fatal(err)
						}
						f, err := os.Create(filepath.Join(dir, page+"-"+theme+".png"))
						if err != nil {
							t.Fatal(err)
						}
						err = png.Encode(f, tt.Image())
						closeErr := f.Close()
						if err != nil {
							t.Fatal(err)
						}
						if closeErr != nil {
							t.Fatal(closeErr)
						}
					}
				})
			}
		}
	}
}

func previewCaptureActions(t *testing.T) *CaptureActions {
	t.Helper()
	return &CaptureActions{
		QuickSelect: func(_ context.Context, _ time.Duration, _ settings.Preferences, done func(error)) { done(nil) },
		Import: func(_ context.Context, _, _ string, done func(*capture.Document, error)) {
			done(testCaptureDocument(t), nil)
		},
	}
}
