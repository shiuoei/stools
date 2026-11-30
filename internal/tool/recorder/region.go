package recorder

import (
	"errors"
	"image"
	"math"
)

const (
	EdgeLeft = 1 << iota
	EdgeTop
	EdgeRight
	EdgeBottom
)

// Region owns physical-pixel geometry. Every operation keeps an even-sized
// rectangle inside the selected source; it never expands an accepted crop.
type Region struct {
	Width, Height int
	Rect          image.Rectangle
}

func (r *Region) Set(rect image.Rectangle) error {
	next, err := (Config{Source: Source{Width: r.Width, Height: r.Height}, Crop: rect}).Rectangle()
	if rect.Empty() || err != nil {
		return errors.New("请选择至少 2×2 像素的有效区域")
	}
	r.Rect = next
	return nil
}

func (r *Region) Move(dx, dy int) {
	if r.Rect.Empty() {
		return
	}
	dx = min(max(dx, -r.Rect.Min.X), r.Width-r.Rect.Max.X)
	dy = min(max(dy, -r.Rect.Min.Y), r.Height-r.Rect.Max.Y)
	r.Rect = r.Rect.Add(image.Pt(dx, dy))
}

func (r *Region) Size(width, height int) error {
	if r.Rect.Empty() {
		return errors.New("请先拖动框选区域")
	}
	width = min(max(2, width), r.Width-r.Rect.Min.X)
	height = min(max(2, height), r.Height-r.Rect.Min.Y)
	return r.Set(image.Rect(r.Rect.Min.X, r.Rect.Min.Y, r.Rect.Min.X+width, r.Rect.Min.Y+height))
}

func (r *Region) Resize(edges, dx, dy int) {
	if r.Rect.Empty() {
		return
	}
	q := r.Rect
	if edges&EdgeLeft != 0 {
		q.Min.X = min(max(0, q.Min.X+dx), q.Max.X-2)
		q.Min.X += q.Dx() % 2
	}
	if edges&EdgeTop != 0 {
		q.Min.Y = min(max(0, q.Min.Y+dy), q.Max.Y-2)
		q.Min.Y += q.Dy() % 2
	}
	if edges&EdgeRight != 0 {
		q.Max.X = min(max(q.Min.X+2, q.Max.X+dx), r.Width)
	}
	if edges&EdgeBottom != 0 {
		q.Max.Y = min(max(q.Min.Y+2, q.Max.Y+dy), r.Height)
	}
	_ = r.Set(q)
}

// RegionFromPoints converts logical positions inward so fractional DPI never
// admits pixels outside the gesture. An empty gesture never means full screen.
func RegionFromPoints(x0, y0, x1, y1 float64, width, height int, source Source) (image.Rectangle, error) {
	if width <= 0 || height <= 0 || math.IsNaN(x0+y0+x1+y1) || math.IsInf(x0+y0+x1+y1, 0) {
		return image.Rectangle{}, errors.New("显示器尺寸或选区无效")
	}
	sx, sy := float64(source.Width)/float64(width), float64(source.Height)/float64(height)
	q := image.Rect(int(math.Ceil(min(x0, x1)*sx)), int(math.Ceil(min(y0, y1)*sy)), int(math.Floor(max(x0, x1)*sx)), int(math.Floor(max(y0, y1)*sy)))
	r := Region{Width: source.Width, Height: source.Height}
	err := r.Set(q)
	return r.Rect, err
}
