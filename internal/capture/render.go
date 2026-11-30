package capture

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var fontOnce sync.Once
var annotationFont *opentype.Font

func loadFont() *opentype.Font {
	fontOnce.Do(func() {
		paths := []string{filepath.Join(os.Getenv("WINDIR"), "Fonts", "msyh.ttc"), "/System/Library/Fonts/PingFang.ttc", "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"}
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			collection, err := opentype.ParseCollection(data)
			if err != nil {
				continue
			}
			f, err := collection.Font(0)
			if err == nil {
				annotationFont = f
				return
			}
		}
		annotationFont, _ = opentype.Parse(goregular.TTF)
	})
	return annotationFont
}

func paint(dst, base *image.NRGBA, m Mark) {
	if len(m.Points) == 0 {
		return
	}
	a, b := m.Points[0], m.Points[len(m.Points)-1]
	switch m.Kind {
	case Text:
		drawText(dst, a, m.Text, m.Size, m.Color)
	case Number:
		disc(dst, a, max(10, m.Size*0.65), m.Color, false)
		label := strconv.Itoa(m.Number)
		drawText(dst, Point{a.X - m.Size*float64(len(label))*0.3, a.Y - m.Size*0.65}, label, m.Size, color.NRGBA{255, 255, 255, 255})
		if m.Text != "" {
			drawText(dst, Point{a.X + m.Size, a.Y - m.Size*0.65}, m.Text, m.Size, m.Color)
		}
	case Rectangle:
		line(dst, a, Point{b.X, a.Y}, m.Width, m.Color, false)
		line(dst, Point{b.X, a.Y}, b, m.Width, m.Color, false)
		line(dst, b, Point{a.X, b.Y}, m.Width, m.Color, false)
		line(dst, Point{a.X, b.Y}, a, m.Width, m.Color, false)
	case Ellipse:
		cx, cy, rx, ry := (a.X+b.X)/2, (a.Y+b.Y)/2, math.Abs(b.X-a.X)/2, math.Abs(b.Y-a.Y)/2
		steps := int(min(2048, max(32, math.Pi*(rx+ry))))
		prev := Point{cx + rx, cy}
		for i := 1; i <= steps; i++ {
			angle := 2 * math.Pi * float64(i) / float64(steps)
			next := Point{cx + rx*math.Cos(angle), cy + ry*math.Sin(angle)}
			line(dst, prev, next, m.Width, m.Color, false)
			prev = next
		}
	case Line, Arrow:
		line(dst, a, b, m.Width, m.Color, false)
		if m.Kind == Arrow {
			theta := math.Atan2(b.Y-a.Y, b.X-a.X)
			length := max(12, m.Width*4)
			for _, offset := range []float64{-math.Pi / 6, math.Pi / 6} {
				p := Point{b.X - length*math.Cos(theta+offset), b.Y - length*math.Sin(theta+offset)}
				line(dst, p, b, m.Width, m.Color, false)
			}
		}
	case Brush, Eraser:
		erase := m.Kind == Eraser
		if len(m.Points) == 1 {
			disc(dst, a, m.Width/2, m.Color, erase)
		}
		for i := 1; i < len(m.Points); i++ {
			line(dst, m.Points[i-1], m.Points[i], m.Width, m.Color, erase)
		}
	case Mosaic:
		size := max(4, int(m.Width))
		for i, p := range m.Points {
			if i > 0 {
				q := m.Points[i-1]
				n := max(1, int(math.Hypot(p.X-q.X, p.Y-q.Y)/float64(size/2)))
				for j := 0; j <= n; j++ {
					t := float64(j) / float64(n)
					mosaic(dst, base, Point{q.X + (p.X-q.X)*t, q.Y + (p.Y-q.Y)*t}, size)
				}
			} else {
				mosaic(dst, base, p, size)
			}
		}
	}
}

func disc(dst *image.NRGBA, p Point, radius float64, c color.NRGBA, erase bool) {
	radius = max(0.5, radius)
	r := image.Rect(int(p.X-radius)-1, int(p.Y-radius)-1, int(p.X+radius)+2, int(p.Y+radius)+2).Intersect(dst.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if math.Hypot(float64(x)+0.5-p.X, float64(y)+0.5-p.Y) <= radius {
				if erase {
					dst.SetNRGBA(x, y, color.NRGBA{})
				} else {
					dst.SetNRGBA(x, y, c)
				}
			}
		}
	}
}

func line(dst *image.NRGBA, a, b Point, width float64, c color.NRGBA, erase bool) {
	// Clip endpoints before stepping; imported vectors never allocate unbounded paths.
	steps := int(min(32768, max(1, math.Ceil(math.Hypot(b.X-a.X, b.Y-a.Y)))))
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		disc(dst, Point{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t}, width/2, c, erase)
	}
}

func mosaic(dst, base *image.NRGBA, p Point, size int) {
	// Align blocks in image space and use opaque averages: hidden pixels cannot show through.
	x, y := int(p.X)/size*size, int(p.Y)/size*size
	r := image.Rect(x, y, x+size, y+size).Intersect(base.Bounds())
	if r.Empty() {
		return
	}
	var red, green, blue uint64
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := base.NRGBAAt(x, y)
			red += uint64(c.R)
			green += uint64(c.G)
			blue += uint64(c.B)
		}
	}
	n := uint64(r.Dx() * r.Dy())
	c := color.NRGBA{uint8(red / n), uint8(green / n), uint8(blue / n), 255}
	draw.Draw(dst, r, image.NewUniform(c), image.Point{}, draw.Src)
}

func drawText(dst *image.NRGBA, p Point, text string, size float64, c color.NRGBA) {
	face, err := opentype.NewFace(loadFont(), &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return
	}
	defer face.Close()
	y := int(p.Y) + face.Metrics().Ascent.Ceil()
	for _, line := range strings.Split(text, "\n") {
		d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: face, Dot: fixed.P(int(p.X), y)}
		d.DrawString(line)
		y += int(size * 1.3)
	}
}
