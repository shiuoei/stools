package desktop

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/ocr"
	"github.com/shiuoei/stools/internal/settings"
)

func TestOCRComponentStatus(t *testing.T) {
	if !ocr.Available {
		t.Skip("unsupported platform")
	}
	s, _ := fixture(t)
	s.page = "capture"
	state := ocr.Installed
	installs := 0
	s.d.Capture = &CaptureActions{
		InspectOCR: func(_ context.Context, done func(ocr.ComponentState)) { done(state) },
		InstallOCR: func(_ context.Context, done func(error)) { installs++; state = ocr.Installed; done(nil) },
	}
	tt := ui.NewTester(s.View, 1280, 760)
	click(t, tt, "截图设置")
	click(t, tt, "OCR 与图床")
	check := func(label string, missing bool) {
		t.Helper()
		if !tt.HasText(label) || tt.HasText("安装 OCR 组件") != missing || tt.HasText("下载约 116 MB，包含两种模型和运行库") != missing {
			t.Fatalf("unexpected OCR controls for %s", label)
		}
	}
	check("OCR 组件已安装（Small 和 Tiny）", false)
	state = ocr.Bundled
	click(t, tt, "重新检查")
	check("便携版已包含 OCR 组件（Small 和 Tiny）", false)
	state = ocr.Damaged
	click(t, tt, "重新检查")
	check("OCR 组件校验失败，请检查本地文件", false)
	state = ocr.Missing
	click(t, tt, "重新检查")
	check("安装 OCR 组件", true)
	if installs != 0 {
		t.Fatal("inspection triggered installation")
	}
	click(t, tt, "安装 OCR 组件")
	check("OCR 组件已安装（Small 和 Tiny）", false)
	if installs != 1 {
		t.Fatal("expected a single install")
	}
}

func testCaptureDocument(t *testing.T) *capture.Document {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 720, 420))
	for y := 0; y < 420; y++ {
		for x := 0; x < 720; x++ {
			c := color.NRGBA{239, 243, 249, 255}
			if x > 50 && x < 670 && y > 48 && y < 370 {
				c = color.NRGBA{255, 255, 255, 255}
			}
			if x > 76 && x < 420 && y > 90 && y < 108 {
				c = color.NRGBA{30, 41, 59, 255}
			}
			if x > 76 && x < 590 && y > 140 && y < 152 {
				c = color.NRGBA{171, 183, 199, 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	doc, err := capture.New(img)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func settleCapture(t *testing.T, s *Shell, tt *ui.Tester, queue chan func()) {
	t.Helper()
	for s.capture.rendering {
		select {
		case fn := <-queue:
			fn()
			tt.Frame()
		case <-time.After(5 * time.Second):
			t.Fatal("preview render did not finish")
		}
	}
}

func TestCaptureWorkflowAndCanvasCoordinates(t *testing.T) {
	s, queue := fixture(t)
	var outputAction string
	var outputBounds image.Rectangle
	s.d.Capture = &CaptureActions{
		Select: func(_ context.Context, _ time.Duration, done func(*capture.Document, error)) {
			done(testCaptureDocument(t), nil)
		},
		Import: func(_ context.Context, _ string, _ string, done func(*capture.Document, error)) {
			done(testCaptureDocument(t), nil)
		},
		Output: func(_ context.Context, snapshot capture.Snapshot, action string, _ settings.CapturePreferences, done func(string, error)) {
			outputAction = action
			outputBounds = snapshot.Bounds()
			done("完成", nil)
		},
		SetHotkey: func(string) error { return nil },
	}
	tt := ui.NewTester(s.View, 1280, 760)
	click(t, tt, "图像与屏幕")
	click(t, tt, "启动 截图与标注")
	click(t, tt, "区域截图")
	settleCapture(t, s, tt, queue)
	if s.capture.doc == nil || s.capture.bitmap == nil {
		t.Fatal("capture did not open editor")
	}
	click(t, tt, "箭头")
	r, ok := tt.Find("图片画布")
	if !ok {
		t.Fatal("missing canvas")
	}
	fit := imageFit(r.W, r.H, s.capture.doc.Bounds())
	x0, y0 := r.X+fit.X+fit.W*.2, r.Y+fit.Y+fit.H*.3
	x1, y1 := r.X+fit.X+fit.W*.7, r.Y+fit.Y+fit.H*.6
	tt.Press(x0, y0)
	tt.Move(x1, y1)
	tt.Release(x1, y1)
	settleCapture(t, s, tt, queue)
	marks := s.capture.doc.Marks()
	if len(marks) != 1 || marks[0].Kind != capture.Arrow {
		t.Fatalf("marks %+v", marks)
	}
	if marks[0].Points[0].X < 140 || marks[0].Points[0].X > 148 {
		t.Fatalf("wrong image coordinates %+v", marks[0].Points)
	}
	click(t, tt, "撤销")
	settleCapture(t, s, tt, queue)
	if len(s.capture.doc.Marks()) != 0 {
		t.Fatal("undo failed")
	}
	click(t, tt, "重做")
	settleCapture(t, s, tt, queue)
	if len(s.capture.doc.Marks()) != 1 {
		t.Fatal("redo failed")
	}
	click(t, tt, "更多操作")
	if err := tt.ChooseMenuItem("清除墨迹"); err != nil {
		t.Fatal(err)
	}
	settleCapture(t, s, tt, queue)
	if len(s.capture.doc.Marks()) != 0 {
		t.Fatal("clear ink menu failed")
	}
	click(t, tt, "撤销")
	settleCapture(t, s, tt, queue)
	click(t, tt, "复制图片")
	if outputAction != "copy" || outputBounds.Dx() != 720 {
		t.Fatal("wrong export snapshot")
	}
	click(t, tt, "复制并关闭")
	if outputAction != "copyClose" || s.capture.doc != nil {
		t.Fatal("copy and close failed")
	}
	click(t, tt, "导入图片")
	settleCapture(t, s, tt, queue)
	click(t, tt, "截图设置")
	click(t, tt, "编辑快捷键")
	click(t, tt, "快捷键 移动")
	tt.Key(ui.Alt, ui.KeyR)
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyB)
	click(t, tt, "保存截图设置")
	if !strings.Contains(s.prefs.Capture.Bindings, "Ctrl+Shift+B") {
		t.Fatalf("binding recording failed: %s / %s", s.prefs.Capture.Bindings, s.capture.status)
	}
}

func TestCaptureStaleCallbacksAndShortcutConflict(t *testing.T) {
	s, _ := fixture(t)
	var callback func(*capture.Document, error)
	s.d.Capture = &CaptureActions{Select: func(_ context.Context, _ time.Duration, done func(*capture.Document, error)) { callback = done }}
	s.StartCapture(0, "edit")
	s.cancelCapture()
	callback(testCaptureDocument(t), nil)
	if s.capture.doc != nil {
		t.Fatal("canceled capture accepted a late callback")
	}
	s.capture.bindings["copy"] = "2"
	s.saveCaptureSettings()
	if !strings.Contains(s.capture.status, "冲突") {
		t.Fatal(s.capture.status)
	}
}

func TestCapturePreview(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, size := range []struct{ w, h int }{{1280, 760}, {1100, 680}} {
			for mode := -2; mode < 4; mode++ {
				name := fmt.Sprintf("%s/%dx%d/%d", theme, size.w, size.h, mode)
				t.Run(name, func(t *testing.T) {
					s, _ := fixture(t)
					s.page = "capture"
					s.prefs.Theme = theme
					s.d.Capture = &CaptureActions{InstallOCR: func(context.Context, func(error)) {}}
					if mode == -1 {
						p := testCaptureDocument(t)
						_ = p.Add(capture.Mark{Kind: capture.Arrow, Points: []capture.Point{{X: 480, Y: 240}, {X: 420, Y: 150}}, Color: color.NRGBA{255, 59, 48, 255}, Width: 4})
						img, err := p.Snapshot().Render(context.Background())
						if err != nil {
							t.Fatal(err)
						}
						s.capture.doc = p
						s.capture.bitmap = ui.NewBitmap(img)
						s.capture.renderedBounds = p.Bounds()
					} else if mode >= 0 {
						s.page = "capture-settings"
						s.capture.settingsTab = mode
						s.capture.ocrState = ocr.Installed
					}
					tt := ui.NewTester(s.View, size.w, size.h)
					for _, a := range tt.AccessAll() {
						if a.Role != ui.RoleButton {
							continue
						}
						if a.Name == "" {
							t.Fatal("unnamed button")
						}
						if mode == 1 || mode == 2 {
							continue
						}
						b := a.Bounds
						if b.W <= 0 || b.H <= 0 || b.X < 0 || b.Y < 0 || b.X+b.W > float32(size.w)+1 || b.Y+b.H > float32(size.h)+1 {
							t.Errorf("button outside viewport: %s %+v", a.Name, b)
						}
					}
					if mode == -1 {
						r, ok := tt.Find("图片画布")
						if !ok || r.H < 120 {
							t.Fatalf("canvas too small %+v", r)
						}
					}
					if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" && size.w == 1280 {
						if err := os.MkdirAll(dir, 0o755); err != nil {
							t.Fatal(err)
						}
						f, err := os.Create(filepath.Join(dir, fmt.Sprintf("capture-%d-%s.png", mode, theme)))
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
