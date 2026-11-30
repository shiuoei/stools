package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/settings"
)

func quickFixture(t *testing.T) (*QuickCapture, *ui.Tester, chan func(), *int, *[]string) {
	t.Helper()
	queue := make(chan func(), 16)
	completed := new(int)
	actions := new([]string)
	q := NewQuickCapture(testCaptureDocument(t), image.Rect(90, 60, 810, 480), settings.Default(), func(fn func()) { queue <- fn },
		func(_ context.Context, snap capture.Snapshot, action string, _ settings.CapturePreferences, done func(string, error)) {
			*actions = append(*actions, action)
			if snap.Bounds().Dx() != 720 || snap.Bounds().Dy() != 420 {
				t.Fatal("output did not use the selection snapshot")
			}
			done("操作完成", nil)
		}, func() { *completed++ })
	t.Cleanup(q.Close)
	tt := ui.NewTester(q.View, 1280, 760)
	settleCapture(t, q.editor, tt, queue)
	return q, tt, queue, completed, actions
}

func TestQuickCaptureAnnotationAndComplete(t *testing.T) {
	q, tt, queue, completed, actions := quickFixture(t)
	click(t, tt, "箭头")
	r, ok := tt.Find("图片画布")
	if !ok {
		t.Fatal("no floating image canvas")
	}
	tt.Press(r.X+r.W*.2, r.Y+r.H*.2)
	tt.Move(r.X+r.W*.8, r.Y+r.H*.8)
	tt.Release(r.X+r.W*.8, r.Y+r.H*.8)
	settleCapture(t, q.editor, tt, queue)
	if len(q.editor.capture.doc.Marks()) != 1 {
		t.Fatal("floating annotation did not commit")
	}
	click(t, tt, "撤销")
	settleCapture(t, q.editor, tt, queue)
	if len(q.editor.capture.doc.Marks()) != 0 {
		t.Fatal("floating undo did not apply")
	}
	click(t, tt, "重做")
	settleCapture(t, q.editor, tt, queue)
	click(t, tt, "复制图片")
	if *completed != 0 || len(*actions) != 1 || (*actions)[0] != "copy" {
		t.Fatal("copy must keep the editor open")
	}
	tt.Key(0, ui.KeyEnter)
	if *completed != 1 || len(*actions) != 2 || (*actions)[1] != "copyClose" || !q.editor.closed {
		t.Fatal("complete must copy and release the session exactly once")
	}
	q.finish()
	if *completed != 1 {
		t.Fatal("duplicate completion")
	}
}

func TestQuickCaptureCancelBusyAndLateResults(t *testing.T) {
	q, tt, _, completed, _ := quickFixture(t)
	var outputCtx context.Context
	var callback func(string, error)
	q.editor.d.Capture.Output = func(ctx context.Context, _ capture.Snapshot, _ string, _ settings.CapturePreferences, done func(string, error)) {
		outputCtx, callback = ctx, done
	}
	click(t, tt, "复制图片")
	tt.Key(0, ui.KeyEscape)
	if *completed != 1 || outputCtx.Err() == nil || !q.editor.closed {
		t.Fatal("Esc did not cancel the worker and close the overlay")
	}
	callback("late result", nil)
	if q.editor.capture.status == "late result" || *completed != 1 {
		t.Fatal("closed session accepted a late result")
	}
}

func TestQuickCapturePinFinishesAndTabRestoresToolbar(t *testing.T) {
	q, tt, _, completed, actions := quickFixture(t)
	tt.Key(0, ui.KeyTab)
	if !q.editor.capture.hideToolbar {
		t.Fatal("Tab did not hide the toolbar")
	}
	tt.Key(0, ui.KeyTab)
	if q.editor.capture.hideToolbar {
		t.Fatal("Tab did not restore the toolbar")
	}
	click(t, tt, "置顶贴图")
	if *completed != 1 || len(*actions) != 1 || (*actions)[0] != "pin" {
		t.Fatal("pin must finish the quick session after creating its window")
	}
}

func TestQuickCaptureTextFocusAndOutputError(t *testing.T) {
	q, tt, queue, completed, _ := quickFixture(t)
	click(t, tt, "文字")
	click(t, tt, "标注文字")
	tt.Type("截图文字")
	q.editor.d.Capture.Output = func(_ context.Context, _ capture.Snapshot, _ string, _ settings.CapturePreferences, done func(string, error)) {
		done("", errors.New("保存已取消"))
	}
	click(t, tt, "保存图片")
	if q.editor.capture.status != "保存已取消" || *completed != 0 {
		t.Fatal("a failed/canceled output must retain the image")
	}
	click(t, tt, "标注文字")
	tt.Key(0, ui.KeyEscape)
	if *completed != 1 {
		t.Fatal("Escape did not work with text focus")
	}
	for len(queue) > 0 {
		(<-queue)()
	}
}

func TestQuickCaptureRoutingAndCancellation(t *testing.T) {
	s, _ := fixture(t)
	var callback func(error)
	var operationCtx context.Context
	s.d.Capture = &CaptureActions{QuickSelect: func(ctx context.Context, delay time.Duration, p settings.Preferences, done func(error)) {
		operationCtx, callback = ctx, done
		if delay != 3*time.Second || p.Capture.GlobalShortcut == "" {
			t.Fatal("missing quick capture preferences/delay")
		}
	}}
	s.StartCapture(3*time.Second, "edit")
	if !s.capture.busy {
		t.Fatal("main shell must keep the quick session active")
	}
	s.cancelCapture()
	callback(nil)
	if operationCtx.Err() == nil || s.capture.busy || s.capture.doc != nil || s.capture.status != "操作已取消" {
		t.Fatal("quick capture routing ignored cancellation")
	}
}

func TestCapturePreviewQuick(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, pos := range []struct {
			name string
			r    image.Rectangle
		}{{"normal", image.Rect(90, 60, 810, 480)}, {"edge", image.Rect(1000, 590, 1200, 740)}, {"full", image.Rect(0, 0, 1280, 760)}} {
			t.Run(theme+"/"+pos.name, func(t *testing.T) {
				q, tt, _, _, _ := quickFixture(t)
				q.editor.prefs.Theme = theme
				q.selection = pos.r
				// A synthetic desktop makes transparency visible in the PNG preview;
				// no real desktop pixels are used or persisted by UI tests.
				tt = ui.NewTester(func(c *ui.Context) {
					bg := ui.Hex("#DDE5EF")
					if theme == "dark" {
						bg = ui.Hex("#363F50")
					}
					ui.Box(c).Fill().Background(bg).Children(func() { q.View(c) })
				}, 1280, 760)
				q.options = pos.name == "edge"
				if pos.name == "edge" {
					q.editor.capture.result = "示例识别结果"
				}
				tt.Frame()
				for _, a := range tt.AccessAll() {
					if a.Role == ui.RoleButton || a.Role == ui.RoleTextField {
						r := a.Bounds
						if a.Name == "" || r.X < 0 || r.Y < 0 || r.W <= 0 || r.H <= 0 || r.X+r.W > 1281 || r.Y+r.H > 761 {
							t.Errorf("inaccessible floating control %s: %+v", a.Name, r)
						}
					}
				}
				if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" {
					f, err := os.Create(filepath.Join(dir, fmt.Sprintf("capture-quick-%s-%s.png", pos.name, theme)))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(f, tt.Image())
					closeErr := f.Close()
					if err != nil || closeErr != nil {
						t.Fatalf("write preview: %v %v", err, closeErr)
					}
				}
			})
		}
	}
}
