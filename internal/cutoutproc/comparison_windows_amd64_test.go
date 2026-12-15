package cutoutproc

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Render only public product fixtures. No portrait previews or user input.
func TestCutoutComparison(t *testing.T) {
	root := os.Getenv("STOOLS_CUTOUT_BENCH")
	if root == "" {
		t.Skip("requires benchmark outputs")
	}
	dir := filepath.Join(root, "previews", "cutout")
	fixtures := filepath.Join(root, "_cache", "cutout", "products")
	const w, h = 220, 190
	sheet := image.NewRGBA(image.Rect(0, 0, 5*w, 4*h+36))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{29, 38, 51, 255}), image.Point{}, draw.Src)
	label := font.Drawer{Dst: sheet, Src: image.White, Face: basicfont.Face7x13}
	for c, name := range []string{"Source", "Target mask", "U2-Netp", "U2-Net", "IS-Net"} {
		label.Dot = fixed.P(c*w+12, 22)
		label.DrawString(name)
	}
	for i := range 4 {
		for c, model := range []string{"", "", "u2netp", "u2net", "isnet-general-use"} {
			path := filepath.Join(dir, fmt.Sprintf("%s-%d.png", model, i))
			if c == 0 {
				path = filepath.Join(fixtures, fmt.Sprintf("%03d.img", i))
			}
			if c == 1 {
				path = filepath.Join(fixtures, fmt.Sprintf("%03d.png", i))
			}
			src := fixture(t, path)
			x, y := c*w, i*h+34
			box := image.Rect(x+3, y, x+w-3, y+h-6)
			draw.Draw(sheet, box, image.NewUniform(color.Gray{226}), image.Point{}, draw.Src)
			scale := min(float64(box.Dx())/float64(src.Bounds().Dx()), float64(box.Dy())/float64(src.Bounds().Dy()))
			size := image.Pt(int(scale*float64(src.Bounds().Dx())), int(scale*float64(src.Bounds().Dy())))
			p := box.Min.Add(box.Size().Sub(size).Div(2))
			xdraw.BiLinear.Scale(sheet, image.Rectangle{Min: p, Max: p.Add(size)}, src, src.Bounds(), draw.Over, nil)
		}
	}
	f, err := os.Create(filepath.Join(dir, "comparison.png"))
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, sheet)
	if e := f.Close(); err != nil || e != nil {
		t.Fatal("save comparison")
	}
}
