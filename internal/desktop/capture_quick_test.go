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
	"github.com/shiuoei/stools/internal/ocr"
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
	tt.ClickAt(210, 170)
	tt.Type("截图文字")
	q.editor.d.Capture.Output = func(_ context.Context, _ capture.Snapshot, _ string, _ settings.CapturePreferences, done func(string, error)) {
		done("", errors.New("保存已取消"))
	}
	click(t, tt, "保存图片")
	if q.editor.capture.status != "保存已取消" || *completed != 0 {
		t.Fatal("a failed/canceled output must retain the image")
	}
	settleCapture(t, q.editor, tt, queue)
	if q.editor.capture.doc.MarkCount() != 1 {
		t.Fatal("save did not include the caption")
	}
	tt.ClickAt(210, 170)
	tt.Key(0, ui.KeyEscape)
	if *completed != 0 || q.editor.capture.edit != nil {
		t.Fatal("first Escape must only cancel the text edit")
	}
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
		}{{"normal", image.Rect(90, 60, 810, 480)}, {"edge", image.Rect(1000, 590, 1200, 740)}, {"full", image.Rect(0, 0, 1280, 760)}, {"ocr", image.Rect(90, 60, 810, 480)}, {"text", image.Rect(90, 60, 810, 480)}, {"ellipse", image.Rect(90, 60, 810, 480)}, {"selection", image.Rect(90, 60, 810, 480)}} {
			t.Run(theme+"/"+pos.name, func(t *testing.T) {
				q, tt, _, _, _ := quickFixture(t)
				q.editor.prefs.Theme = theme
				q.selection = pos.r
				// A synthetic desktop makes transparency visible in the PNG preview;
				// no real desktop pixels are used or persisted by UI tests.
				sel := CaptureSelection{Rect: pos.r}
				tt = ui.NewTester(func(c *ui.Context) {
					bg := ui.Hex("#DDE5EF")
					if theme == "dark" {
						bg = ui.Hex("#363F50")
					}
					ui.Box(c).Fill().Background(bg).Children(func() {
						if pos.name == "selection" {
							sel.View(c, q.editor.capture.bitmap, image.Rect(0, 0, 1280, 760), &q.editor.prefs, false, func(image.Rectangle, image.Rectangle, string) {}, func() {})
							return
						}
						q.View(c)
					})
				}, 1280, 760)
				q.options = pos.name == "edge"
				if pos.name == "edge" {
					q.editor.capture.result = "示例识别结果"
				}
				tt.Frame()
				switch pos.name {
				case "ocr":
					q.SetRecognizer(fixtureOCR)
					click(t, tt, "识别文字")
				case "text":
					click(t, tt, "文字")
					tt.ClickAt(220, 248)
					tt.Type("请确认这个位置")
				case "ellipse":
					click(t, tt, "椭圆")
					tt.Press(149, 124)
					tt.Move(536, 188)
				}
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

func TestCaptureSelectionAdjustThenChooseTool(t *testing.T) {
	var sel CaptureSelection
	prefs := settings.Default()
	var rect, pixels image.Rectangle
	var action string
	bitmap := ui.NewBitmap(image.NewNRGBA(image.Rect(0, 0, 16, 16)))
	tt := ui.NewTester(func(c *ui.Context) {
		sel.View(c, bitmap, image.Rect(0, 0, 1600, 950), &prefs, false, func(r, p image.Rectangle, a string) { rect, pixels, action = r, p, a }, func() {})
	}, 1280, 760)
	tt.Press(521, 301)
	tt.Move(101, 61)
	tt.Release(101, 61)
	if sel.Rect != image.Rect(101, 61, 521, 301) || action != "" {
		t.Fatal("released selection must remain adjustable")
	}
	tt.Press(300, 200)
	tt.Move(350, 250)
	tt.Release(350, 250)
	tt.Press(571, 351)
	tt.Move(600, 400)
	tt.Release(600, 400)
	if sel.Rect != image.Rect(151, 111, 600, 400) {
		t.Fatalf("move or resize failed %v", sel.Rect)
	}
	tt.Press(280, 220)
	tt.Move(10, 10)
	tt.CancelPress()
	if sel.Rect != image.Rect(151, 111, 600, 400) {
		t.Fatal("canceled drag changed selection")
	}
	click(t, tt, "椭圆")
	if action != "ellipse" || rect != sel.Rect || pixels != image.Rect(189, 139, 750, 500) {
		t.Fatalf("wrong action or crop %s %v %v", action, rect, pixels)
	}
}

func TestQuickCaptureEllipseMoveAndResize(t *testing.T) {
	q, tt, queue, _, _ := quickFixture(t)
	a := &q.editor.capture
	click(t, tt, "椭圆")
	tt.ClickAt(240, 180)
	settleCapture(t, q.editor, tt, queue)
	initial, ok := a.doc.MarkAt(0)
	if !ok || initial.Bounds().Dx() < 70 || initial.Bounds().Dy() < 40 {
		t.Fatal("click must place a visible ellipse")
	}
	rev := a.doc.Revision()
	tt.Press(240, 180)
	tt.Move(300, 220)
	if a.gesture == nil || a.gesture.Points[0].X < initial.Points[0].X+59 || a.doc.Revision() != rev {
		t.Fatal("missing live preview or premature commit")
	}
	tt.CancelPress()
	if a.gesture != nil || a.doc.Revision() != rev {
		t.Fatal("cancel must discard the move")
	}
	click(t, tt, "移动")
	tt.Press(240, 180)
	tt.Move(300, 220)
	tt.Release(300, 220)
	settleCapture(t, q.editor, tt, queue)
	moved, _ := a.doc.MarkAt(0)
	if a.doc.Revision() != rev+1 || moved.Points[0].X < initial.Points[0].X+59 {
		t.Fatal("move did not commit exactly once")
	}
	tt.Press(342, 244)
	tt.Move(400, 280)
	tt.Release(400, 280)
	settleCapture(t, q.editor, tt, queue)
	resized, _ := a.doc.MarkAt(0)
	if resized.Bounds().Dx() < 130 || resized.Points[0] != moved.Points[0] {
		t.Fatal("dragging corner must resize around opposite corner")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	settleCapture(t, q.editor, tt, queue)
	undone, _ := a.doc.MarkAt(0)
	if undone.Bounds() != moved.Bounds() || a.moveIndex != -1 {
		t.Fatal("undo resize or selection invalidation failed")
	}
}

func TestQuickCaptureInlineCaption(t *testing.T) {
	q, tt, queue, done, actions := quickFixture(t)
	a := &q.editor.capture
	click(t, tt, "文字")
	tt.ClickAt(232, 255)
	if _, ok := tt.Find("标注文字"); !ok {
		t.Fatal("click did not open caption field")
	}
	tt.Type("位置")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("说明123")
	tt.Key(0, ui.KeyEnter)
	settleCapture(t, q.editor, tt, queue)
	m, ok := a.doc.MarkAt(0)
	if !ok || m.Text != "位置\n说明123" || *done != 0 || len(*actions) != 0 || a.edit != nil {
		t.Fatalf("inline submit failed, marks=%d editing=%t", a.doc.MarkCount(), a.edit != nil)
	}
	tt.ClickAt(242, 289)
	if a.edit == nil || a.edit.index != 0 {
		t.Fatal("second line should reopen original annotation")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("更新")
	tt.ClickAt(550, 350)
	settleCapture(t, q.editor, tt, queue)
	edited, _ := a.doc.MarkAt(0)
	if edited.Text != "更新" || a.doc.MarkCount() != 1 {
		t.Fatal("click outside did not update existing caption")
	}
	tt.Press(240, 260)
	tt.Move(350, 265)
	tt.Release(350, 265)
	settleCapture(t, q.editor, tt, queue)
	moved, _ := a.doc.MarkAt(0)
	if a.edit != nil || moved.Points[0].X < edited.Points[0].X+100 {
		t.Fatal("dragging text should move it without entering edit mode")
	}
	tt.Key(0, ui.KeyEnter)
	if *done != 1 {
		t.Fatal("Enter after editing should finish screenshot")
	}
}

func TestCaptureSelectionShortcutsAndImmediateModes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		quick, full bool
		key         ui.Key
		want        string
	}{
		{"full", true, true, ui.KeyEnter, ""},
		{"complete", true, false, ui.KeyEnter, "copyClose"},
		{"tool", true, false, ui.Key3, "ellipse"},
		{"direct", false, false, ui.KeyUnknown, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sel CaptureSelection
			var prefs *settings.Preferences
			if tc.quick {
				p := settings.Default()
				prefs = &p
			}
			calls := 0
			bitmap := ui.NewBitmap(image.NewNRGBA(image.Rect(0, 0, 8, 8)))
			tt := ui.NewTester(func(c *ui.Context) {
				sel.View(c, bitmap, image.Rect(0, 0, 1280, 760), prefs, false, func(r, p image.Rectangle, a string) {
					calls++
					if a != tc.want || p != r || tc.full != (r == image.Rect(0, 0, 1280, 760)) {
						t.Fatal("wrong first action or region")
					}
				}, func() {})
			}, 1280, 760)
			if !tc.full {
				tt.Press(120, 90)
				tt.Move(620, 440)
				tt.Release(620, 440)
			}
			if tc.quick {
				tt.Key(0, tc.key)
			}
			if calls != 1 {
				t.Fatal("selection must submit exactly once")
			}
		})
	}
}

func TestQuickCaptureShapeStyleAndShift(t *testing.T) {
	q, tt, queue, _, _ := quickFixture(t)
	q.Activate("ellipse")
	tt.Frame()
	a := &q.editor.capture
	fit := imageFit(720, 420, a.doc.Bounds())
	aPtr := q.editor.capturePointer
	aPtr(ui.InputEvent{Kind: ui.InputPointerDown, X: 440, Y: 290, Mods: ui.Shift}, fit)
	aPtr(ui.InputEvent{Kind: ui.InputPointerMove, X: 240, Y: 190, Mods: ui.Shift}, fit)
	aPtr(ui.InputEvent{Kind: ui.InputPointerUp, X: 240, Y: 190, Mods: ui.Shift}, fit)
	settleCapture(t, q.editor, tt, queue)
	m, ok := a.doc.MarkAt(0)
	if !ok || m.Kind != capture.Ellipse || m.Bounds().Dx() != m.Bounds().Dy() {
		t.Fatal("Shift must constrain reverse drag to a circle")
	}
	click(t, tt, "颜色 #007AFF")
	click(t, tt, "增大线宽")
	settleCapture(t, q.editor, tt, queue)
	m, _ = a.doc.MarkAt(0)
	if m.Color.B != 255 || m.Width != 4 {
		t.Fatal("changing style should affect the active ellipse")
	}
	tt.Key(0, ui.KeyDelete)
	settleCapture(t, q.editor, tt, queue)
	if a.doc.MarkCount() != 0 {
		t.Fatal("delete must remove the active ellipse")
	}
}

func TestCaptureWorkspaceTextCompositionAndCancel(t *testing.T) {
	s, queue := fixture(t)
	s.d.Capture = &CaptureActions{}
	s.setCaptureDocument(testCaptureDocument(t))
	tt := ui.NewTester(s.View, 1100, 680)
	settleCapture(t, s, tt, queue)
	click(t, tt, "文字")
	r, _ := tt.Find("图片画布")
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Compose("pin", 3)
	tt.Key(0, ui.KeyEnter)
	if s.capture.edit == nil || s.capture.doc.MarkCount() != 0 {
		t.Fatal("IME confirmation submitted the caption")
	}
	tt.Compose("", 0)
	tt.Type("注释")
	tt.Key(0, ui.KeyEscape)
	if s.capture.edit != nil || s.capture.doc == nil || s.capture.doc.MarkCount() != 0 {
		t.Fatal("canceled input affected the document")
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Type("注释")
	click(t, tt, "确定文字")
	settleCapture(t, s, tt, queue)
	if s.capture.doc.MarkCount() != 1 {
		t.Fatal("workspace caption did not commit")
	}
}
func fixtureOCR(_ context.Context, _ capture.Snapshot, _ settings.CapturePreferences, done func([]ocr.Line, error)) {
	done([]ocr.Line{{Box: image.Rect(76, 90, 420, 110), Text: "截图测试"}, {Box: image.Rect(76, 140, 590, 158), Text: "第二行文字"}}, nil)
}
func TestQuickOCRSelection(t *testing.T) {
	q, tt, _, completed, _ := quickFixture(t)
	q.SetRecognizer(fixtureOCR)
	click(t, tt, "识别文字")
	a := &q.editor.capture
	if a.reading == nil || a.result != "截图测试\n第二行文字" {
		t.Fatal("missing recognition")
	}
	tt.ClickAt(225, 160)
	if a.result != "截图测试" {
		t.Fatal("line hit failed")
	}
	tt.Press(290, 160)
	tt.Move(380, 160)
	tt.Release(380, 160)
	tt.Key(ui.Cmd, ui.KeyC)
	if tt.Clipboard() != "图测" {
		t.Fatal("partial selection failed")
	}
	tt.Press(310, 210)
	tt.Move(380, 160)
	tt.Release(380, 160)
	if a.result != "测试\n第二" {
		t.Fatal("reverse selection failed")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	if a.result != "截图测试\n第二行文字" {
		t.Fatal("select all failed")
	}
	tt.Key(0, ui.KeyEscape)
	if a.reading != nil || *completed != 0 || a.result != "" {
		t.Fatal("escape must return to annotation")
	}
	var late func([]ocr.Line, error)
	q.SetRecognizer(func(_ context.Context, _ capture.Snapshot, _ settings.CapturePreferences, done func([]ocr.Line, error)) {
		late = done
	})
	click(t, tt, "识别文字")
	q.Close()
	late([]ocr.Line{{Text: "late"}}, nil)
	if a.reading != nil {
		t.Fatal("accepted stale recognition")
	}
}
