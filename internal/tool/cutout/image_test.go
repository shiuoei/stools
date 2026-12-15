package cutout

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"slices"
	"testing"
)

func TestCompositeKeepsExistingAlphaAndBounds(t *testing.T) {
	src := image.NewNRGBA(image.Rect(8, 4, 11, 5))
	copy(src.Pix, []byte{255, 0, 0, 128, 100, 100, 100, 0, 11, 22, 33, 255})
	original := slices.Clone(src.Pix)
	mask := image.NewGray(image.Rect(2, 8, 5, 9))
	copy(mask.Pix, []byte{128, 255, 255})
	got, err := Composite(t.Context(), src, mask, nil)
	if err != nil || !slices.Equal(got.Pix, []byte{255, 0, 0, 64, 0, 0, 0, 0, 11, 22, 33, 255}) {
		t.Fatal("straight alpha")
	}
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	got, err = Composite(t.Context(), src, mask, &white)
	if err != nil || !slices.Equal(got.Pix, []byte{255, 191, 191, 255, 255, 255, 255, 255, 11, 22, 33, 255}) || !slices.Equal(src.Pix, original) {
		t.Fatal("background or input mutation")
	}
	if _, err = Composite(t.Context(), src, image.NewGray(image.Rect(0, 0, 1, 1)), nil); err == nil {
		t.Fatal("invalid mask size")
	}
}

func TestInputUsesChannelPlanesAndIgnoresTransparentRGB(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(1, 1, color.NRGBA{R: 255, A: 255})
	a, err := Input(t.Context(), src, ISNet)
	if err != nil {
		t.Fatal(err)
	}
	n := ISNet.Side() * ISNet.Side()
	if len(a) != 3*n || a[n-1] != 0.5 || a[2*n-1] != -0.5 || a[3*n-1] != -0.5 {
		t.Fatal("NCHW mismatch")
	}
	src.SetNRGBA(0, 0, color.NRGBA{G: 255})
	b, err := Input(t.Context(), src, ISNet)
	if err != nil || !slices.Equal(a, b) {
		t.Fatal("hidden RGB affected input")
	}
}

func TestMaskLimitsAndCancellation(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	values := make([]float32, 320*320)
	for i := range values {
		values[i] = 0.5
	}
	mask, err := Mask(t.Context(), U2Net, values, image.Pt(2, 3))
	if err != nil || mask.GrayAt(0, 0).Y != 128 {
		t.Fatal("constant mask")
	}
	for _, bad := range []float32{-1, 1.1, float32(math.NaN()), float32(math.Inf(1))} {
		values[1] = bad
		if _, err := Mask(t.Context(), U2Net, values, image.Pt(1, 1)); err == nil {
			t.Fatal("invalid probability")
		}
	}
	for _, size := range []image.Point{{}, {X: 24000001, Y: 1}, {X: 1, Y: -1}} {
		if _, err := Mask(t.Context(), U2Net, values, size); err == nil {
			t.Fatal("invalid dimensions")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Input(ctx, src, ISNet); !errors.Is(err, context.Canceled) {
		t.Fatal("input did not cancel")
	}
	if _, err := Mask(ctx, U2Net, values, image.Pt(1, 1)); !errors.Is(err, context.Canceled) {
		t.Fatal("mask did not cancel")
	}
	if _, err := Composite(ctx, src, image.NewGray(src.Bounds()), nil); !errors.Is(err, context.Canceled) {
		t.Fatal("output did not cancel")
	}
}

func TestCutoutSelection(t *testing.T) {
	m := image.NewGray(image.Rect(0, 0, 10, 2))
	copy(m.Pix, []byte{0, 70, 200, 255, 80, 0, 0, 250, 200, 0})
	pt := image.Pt(2, 0)
	result, e := Adjust(t.Context(), m, &pt, false)
	if e != nil || result.Pix[1] != 70 || result.Pix[4] != 80 || result.Pix[7] != 0 || m.Pix[7] != 250 {
		t.Fatal("selection or edge alpha lost")
	}
	result, e = Adjust(t.Context(), m, nil, true)
	if e != nil || result.Pix[1] >= 70 || result.Pix[3] != 255 {
		t.Fatal("edge control failed")
	}
	pt = image.Pt(5, 0)
	if _, e = Adjust(t.Context(), m, &pt, false); e == nil {
		t.Fatal("background selected")
	}
}
