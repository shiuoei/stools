package cutout

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestEXIF(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i := range 6 {
		src.SetNRGBA(i%3, i/3, color.NRGBA{R: byte('a' + i), A: 255})
	}
	var encoded bytes.Buffer
	if e := jpeg.Encode(&encoded, src, nil); e != nil {
		t.Fatal(e)
	}
	for i, want := range []string{"abcdef", "cbafed", "fedcba", "defabc", "adbecf", "daebfc", "fcebda", "cfbead"} {
		orientation := uint16(i + 1)
		header := []byte{255, 216, 255, 225, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 18, 1, 3, 0, 1, 0, 0, 0, byte(orientation), 0, 0, 0, 0, 0, 0, 0}
		if jpegOrientation(header) != orientation {
			t.Fatal("missing orientation")
		}
		for j := range len(header) {
			if jpegOrientation(header[:j]) != 1 {
				t.Fatal("truncated metadata")
			}
		}
		img, e := orient(t.Context(), src, orientation)
		if e != nil {
			t.Fatal(e)
		}
		got := ""
		for j := 0; j < len(img.Pix); j += 4 {
			got += string(img.Pix[j])
		}
		if got != want {
			t.Fatal(i+1, got)
		}
		actual, e := Decode(t.Context(), bytes.NewReader(append(header, encoded.Bytes()[2:]...)))
		if e != nil || actual.Bounds() != img.Bounds() {
			t.Fatal("decode orientation", e)
		}
	}
}
func TestCutoutColor(t *testing.T) {
	for _, s := range []string{"#00ffA0", "00ffa0"} {
		bg, e := ParseColor(s)
		if e != nil || bg != (color.RGBA{G: 255, B: 160, A: 255}) {
			t.Fatal("wrong color")
		}
	}
	for _, s := range []string{"#ab", "red", "001100ff", "-00001"} {
		if _, e := ParseColor(s); e == nil {
			t.Fatal("invalid color allowed")
		}
	}
}
