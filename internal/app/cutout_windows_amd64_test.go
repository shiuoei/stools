package app

import (
	"image"
	"image/color"
	"os"
	"testing"

	"github.com/shiuoei/stools/internal/cutoutproc"
)

func TestMain(m *testing.M) {
	cutoutproc.HandleWorker()
	os.Exit(m.Run())
}

// This opt-in smoke test exercises the same verification and process path as
// the desktop adapter. No user files or generated masks are written.
func TestCutoutNative(t *testing.T) {
	dir := os.Getenv("STOOLS_CUTOUT_DIR")
	if dir == "" {
		t.Skip("requires local test bundle")
	}
	src := image.NewNRGBA(image.Rect(0, 0, 640, 480))
	for y := range 480 {
		for x := range 640 {
			c := color.NRGBA{R: 245, G: 245, B: 245, A: 255}
			if (x-320)*(x-320)+(y-240)*(y-240) < 125*125 {
				c = color.NRGBA{R: 255, G: 80, A: 255}
			}
			src.SetNRGBA(x, y, c)
		}
	}
	if _, err := runCutout(t.Context(), t.TempDir(), 1, src); err == nil {
		t.Fatal("missing runtime allowed")
	}
	mask, err := runCutout(t.Context(), dir, 2, src)
	if err != nil {
		t.Fatal(err)
	}
	if mask.Rect != src.Rect || mask.GrayAt(320, 240).Y < 200 || mask.GrayAt(0, 0).Y > 50 {
		t.Fatal("unexpected foreground")
	}
}
