package recorder

import (
	"image"
	"testing"
)

func TestRegionMoveResizeAndFractionalScale(t *testing.T) {
	r := Region{Width: 1920, Height: 1080}
	q, err := RegionFromPoints(1.2, 2.2, 101.8, 102.8, 1280, 720, Source{Width: 1920, Height: 1080})
	if err != nil || q != image.Rect(2, 4, 152, 154) {
		t.Fatal("fractional crop expanded outside gesture")
	}
	if err = r.Set(q); err != nil {
		t.Fatal(err)
	}
	r.Move(-1000, 9999)
	if r.Rect != image.Rect(0, 930, 150, 1080) {
		t.Fatal("move escaped source")
	}
	for edges := 1; edges <= 15; edges++ {
		if edges&EdgeLeft != 0 && edges&EdgeRight != 0 || edges&EdgeTop != 0 && edges&EdgeBottom != 0 {
			continue
		}
		for _, delta := range []image.Point{image.Pt(-9999, -9999), image.Pt(9999, 9999), image.Pt(1, -3)} {
			r.Rect = image.Rect(100, 100, 500, 400)
			r.Resize(edges, delta.X, delta.Y)
			if r.Rect.Empty() || !r.Rect.In(image.Rect(0, 0, r.Width, r.Height)) || r.Rect.Dx()%2 != 0 || r.Rect.Dy()%2 != 0 {
				t.Fatal("resize broke geometry bounds")
			}
		}
	}
	r.Rect = image.Rect(1900, 1000, 1920, 1080)
	if err = r.Size(9999, 9999); err != nil || r.Rect != image.Rect(1900, 1000, 1920, 1080) {
		t.Fatal("numeric size escaped source")
	}
	if err = r.Set(image.Rectangle{}); err == nil {
		t.Fatal("empty selection became fullscreen")
	}
}
