package desktop

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

func TestRecordingRegionEditorRequiresConfirmationAndSupportsAdjustments(t *testing.T) {
	var accepted image.Rectangle
	e := NewRecordingRegionEditor(recorder.Source{Width: 1200, Height: 800}, 1200, 800, false, func(r image.Rectangle) { accepted = r })
	tt := ui.NewTester(e.View, 1200, 800)
	tt.Press(200, 250)
	tt.Move(600, 550)
	tt.Release(600, 550)
	if !accepted.Empty() || e.region.Rect != image.Rect(200, 250, 600, 550) {
		t.Fatal("drag confirmed or lost region")
	}
	tt.Press(400, 400)
	tt.Move(420, 430)
	tt.Release(420, 430)
	if e.region.Rect != image.Rect(220, 280, 620, 580) {
		t.Fatal("moving interior resized region")
	}
	tt.Press(620, 580)
	tt.Move(700, 620)
	tt.Release(700, 620)
	if e.region.Rect != image.Rect(220, 280, 700, 620) {
		t.Fatal("corner resize failed")
	}
	tt.Key(0, ui.KeyRight)
	tt.Key(ui.Shift, ui.KeyDown)
	if e.region.Rect.Min != image.Pt(221, 290) {
		t.Fatal("keyboard physical-pixel movement failed")
	}
	if err := tt.Click("选区宽度"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("320")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if e.region.Rect.Dx() != 320 || !accepted.Empty() {
		t.Fatalf("numeric Enter confirmed selection or failed to apply width: rect=%v field=%v accepted=%v", e.region.Rect, e.w, accepted)
	}
	click(t, tt, "确认录制区域")
	if accepted != e.region.Rect {
		t.Fatal("confirmation lost adjusted crop")
	}
}

func TestRecordingRegionEditorEmptyClickAndCancel(t *testing.T) {
	called := false
	e := NewRecordingRegionEditor(recorder.Source{Width: 1200, Height: 800}, 1200, 800, false, func(r image.Rectangle) {
		called = true
		if !r.Empty() {
			t.Fatal("cancel accepted region")
		}
	})
	tt := ui.NewTester(e.View, 1200, 800)
	tt.ClickAt(300, 300)
	tt.Key(0, ui.KeyEnter)
	if called {
		t.Fatal("empty click became fullscreen")
	}
	tt.Key(0, ui.KeyEscape)
	if !called {
		t.Fatal("escape did not cancel")
	}
}

func TestPreviewRecorderRegion(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, size := range []struct{ w, h int }{{1200, 800}, {640, 480}} {
			e := NewRecordingRegionEditor(recorder.Source{Width: size.w * 2, Height: size.h * 2}, size.w, size.h, dark, func(image.Rectangle) {})
			_ = e.region.Set(image.Rect(80, 80, 600, 400))
			e.sync()
			tt := ui.NewTester(e.View, size.w, size.h)
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleButton {
					b := a.Bounds
					if b.X < 0 || b.Y < 0 || b.X+b.W > float32(size.w)+1 || b.Y+b.H > float32(size.h)+1 {
						t.Fatalf("region toolbar outside display: %s %+v", a.Name, b)
					}
				}
			}
			if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" && size.w == 1200 {
				name := "light"
				if dark {
					name = "dark"
				}
				f, err := os.Create(filepath.Join(dir, "recorder-region-"+name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, tt.Image())
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					t.Fatal("region preview failed")
				}
			}
		}
	}
}
