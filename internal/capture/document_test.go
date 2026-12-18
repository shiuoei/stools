package capture

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pattern(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 13), uint8(y * 17), uint8((x + y) * 11), 255})
		}
	}
	return img
}
func document(t *testing.T) *Document {
	t.Helper()
	d, err := New(pattern(240, 160))
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func render(t *testing.T, d *Document) *image.NRGBA {
	t.Helper()
	img, err := d.Snapshot().Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return img
}
func mark(k Kind) Mark {
	return Mark{Kind: k, Points: []Point{{20, 30}, {100, 90}}, Color: color.NRGBA{255, 0, 0, 255}, Width: 4, Size: 20, Text: "中文 Annotation"}
}

func TestEveryAnnotationProducesPixels(t *testing.T) {
	for _, kind := range []Kind{Rectangle, Ellipse, Line, Arrow, Brush, Text, Number, Mosaic} {
		t.Run(string(kind), func(t *testing.T) {
			d := document(t)
			before := render(t, d)
			if err := d.Add(mark(kind)); err != nil {
				t.Fatal(err)
			}
			after := render(t, d)
			if bytes.Equal(before.Pix, after.Pix) {
				t.Fatal("annotation produced no pixels")
			}
		})
	}
}

func TestEraserRestoresBaseAndUndoRestoresInk(t *testing.T) {
	d := document(t)
	before := render(t, d)
	stroke := Mark{Kind: Brush, Points: []Point{{30, 50}, {100, 50}}, Color: color.NRGBA{255, 0, 0, 255}, Width: 6}
	if err := d.Add(stroke); err != nil {
		t.Fatal(err)
	}
	ink := render(t, d)
	stroke.Kind = Eraser
	stroke.Width = 12
	if err := d.Add(stroke); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before.Pix, render(t, d).Pix) {
		t.Fatal("eraser changed base image or failed to clear ink")
	}
	d.Undo()
	if !bytes.Equal(ink.Pix, render(t, d).Pix) {
		t.Fatal("undo failed")
	}
	d.Redo()
	if !bytes.Equal(before.Pix, render(t, d).Pix) {
		t.Fatal("redo failed")
	}
}

func TestMosaicIsOpaqueAndUniform(t *testing.T) {
	d := document(t)
	m := mark(Mosaic)
	m.Points = []Point{{25, 25}}
	m.Width = 12
	if err := d.Add(m); err != nil {
		t.Fatal(err)
	}
	img := render(t, d)
	expected := img.NRGBAAt(24, 24)
	for y := 24; y < 36; y++ {
		for x := 24; x < 36; x++ {
			if got := img.NRGBAAt(x, y); got != expected || got.A != 255 {
				t.Fatalf("mosaic leaks source pixels at %d,%d: %+v", x, y, got)
			}
		}
	}
}

func TestCropHistorySnapshotAndTextMove(t *testing.T) {
	d := document(t)
	if err := d.Add(mark(Text)); err != nil {
		t.Fatal(err)
	}
	snapshot := d.Snapshot()
	original, err := snapshot.Render(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	d.MoveMark(0, Point{70, 20})
	d.EditText(0, "updated")
	d.Clear(false)
	old, err := snapshot.Render(context.Background())
	if err != nil || !bytes.Equal(old.Pix, original.Pix) {
		t.Fatal("snapshot changed after document mutation")
	}
	d.Undo()
	if d.Marks()[0].Text != "updated" {
		t.Fatal("clear undo lost edits")
	}
	if err := d.SetCrop(image.Rect(15, 20, 80, 100)); err != nil {
		t.Fatal(err)
	}
	if got := render(t, d).Bounds(); got.Dx() != 65 || got.Dy() != 80 {
		t.Fatal(got)
	}
	d.ResetCrop()
	if got := d.Bounds(); got.Dx() != 240 || got.Dy() != 160 {
		t.Fatal(got)
	}
	if err := d.SetCrop(image.Rect(-10, -10, 1, 1)); err == nil {
		t.Fatal("tiny crop accepted")
	}
	marks := d.Marks()
	marks[0].Points[0].X = 99999
	if d.Marks()[0].Points[0].X == 99999 {
		t.Fatal("mutable marks escaped")
	}
}

func TestNumbersAndInvalidMarks(t *testing.T) {
	d := document(t)
	for range 3 {
		if err := d.Add(mark(Number)); err != nil {
			t.Fatal(err)
		}
	}
	d.Undo()
	if err := d.Add(mark(Number)); err != nil {
		t.Fatal(err)
	}
	if d.Marks()[2].Number != 3 || d.CanRedo() {
		t.Fatal("numbering or branching history")
	}
	invalid := mark(Brush)
	invalid.Points[0].X = math.NaN()
	if err := d.Add(invalid); err == nil {
		t.Fatal("NaN accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.Snapshot().Render(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRegionCaptureDiscardsOutsidePixels(t *testing.T) {
	src := pattern(240, 160)
	doc, err := NewRegion(src, image.Rect(20, 30, 70, 90))
	if err != nil {
		t.Fatal(err)
	}
	doc.Undo()
	doc.ResetCrop()
	img := render(t, doc)
	if img.Bounds().Dx() != 50 || img.Bounds().Dy() != 60 || img.NRGBAAt(0, 0) != src.NRGBAAt(20, 30) {
		t.Fatal("region retained pixels outside selection")
	}
}

func TestImageImportsAndAtomicSave(t *testing.T) {
	d := document(t)
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, pattern(32, 24)); err != nil {
		t.Fatal(err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes()) + "#x=1&y=2"
	if imported, err := DecodeDataURL(dataURL); err != nil || imported.Bounds().Dx() != 32 {
		t.Fatalf("import: %v", err)
	}
	for _, bad := range []string{"not an image", "data:image/png;base64,??", "data:text/html;base64,AAAA"} {
		if _, err := DecodeDataURL(bad); err == nil {
			t.Fatal("accepted invalid data URL")
		}
	}
	path := filepath.Join(t.TempDir(), "output.png")
	if err := d.Snapshot().Save(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if err := d.Add(mark(Arrow)); err != nil {
		t.Fatal(err)
	}
	if err := d.Snapshot().Save(context.Background(), path); err != nil {
		t.Fatal("replace:", err)
	}
	got, err := Open(path)
	if err != nil || got.Bounds() != d.Bounds() {
		t.Fatalf("saved image: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := d.Snapshot().Save(ctx, path); err == nil {
		t.Fatal("cancel ignored")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("canceled save changed destination")
	}
	if err := d.Snapshot().Save(context.Background(), filepath.Join(filepath.Dir(path), "output.jpg")); err != nil {
		t.Fatal(err)
	}
	if _, err := New(image.NewUniform(color.White)); err == nil {
		t.Fatal("oversize image accepted")
	}
}

func TestFilenameTokensAndTraversal(t *testing.T) {
	now := time.Date(2026, 11, 27, 20, 5, 6, 123000000, time.FixedZone("CST", 8*3600))
	name, err := Filename("{Y}-{M}-{D}-{H}{m}{s}-{ms}", now)
	if err != nil || name != "2026-11-27-200506-123.png" {
		t.Fatalf("%q %v", name, err)
	}
	for _, bad := range []string{"../image", "a\\b", "{unknown}", "CON", "NUL.txt", strings.Repeat("x", 181)} {
		if _, err := Filename(bad, now); err == nil {
			t.Fatalf("accepted filename %q", bad)
		}
	}
}

func TestMarkPreviewAndReplacementAreIsolated(t *testing.T) {
	d := document(t)
	empty := render(t, d)
	m := mark(Ellipse)
	if err := d.Add(m); err != nil {
		t.Fatal(err)
	}
	before := d.Snapshot()
	old := render(t, d)
	preview, err := d.Without(0).Render(context.Background())
	if err != nil || !bytes.Equal(empty.Pix, preview.Pix) {
		t.Fatal("preview failed to lift selected mark")
	}
	edited, _ := d.MarkAt(0)
	edited.Points[0].X += 30
	if err := d.Replace(0, edited); err != nil {
		t.Fatal(err)
	}
	edited.Points[0].X += 50
	stable, err := before.Render(context.Background())
	actual, _ := d.MarkAt(0)
	if err != nil || !bytes.Equal(stable.Pix, old.Pix) || actual.Points[0].X != 50 {
		t.Fatal("replacement mutated previous snapshot or retained caller points")
	}
	rev := d.Revision()
	if err := d.Replace(0, actual); err != nil || rev != d.Revision() {
		t.Fatal("unchanged mark added a history entry")
	}
	d.Undo()
	if !bytes.Equal(render(t, d).Pix, old.Pix) {
		t.Fatal("undo failed to restore original mark")
	}
}
