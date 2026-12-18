// Package capture implements a UI-independent screenshot and annotation document.
// Coordinates and widths are always original image pixels, independent of DPI/zoom.
package capture

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
)

const (
	MaxPixels    = 24_000_000
	MaxFileBytes = 32 << 20
	MaxMarks     = 500
	MaxPoints    = 4096
)

type Kind string

const (
	Move      Kind = "move"
	Crop      Kind = "crop"
	Rectangle Kind = "rectangle"
	Ellipse   Kind = "ellipse"
	Line      Kind = "line"
	Arrow     Kind = "arrow"
	Brush     Kind = "brush"
	Text      Kind = "text"
	Number    Kind = "number"
	Eraser    Kind = "eraser"
	Mosaic    Kind = "mosaic"
)

type Point struct{ X, Y float64 }
type Mark struct {
	Kind   Kind
	Points []Point
	Color  color.NRGBA
	Width  float64
	Size   float64
	Text   string
	Number int
}

type state struct {
	Marks []Mark
	Crop  image.Rectangle
}

// Document belongs to one UI thread. Snapshot is safe for background rendering.
type Document struct {
	base       *image.NRGBA
	current    state
	undo, redo []state
	revision   uint64
}

func New(src image.Image) (*Document, error) {
	if src == nil {
		return nil, errors.New("没有可编辑的图片")
	}
	return newDocument(src, src.Bounds())
}

func newDocument(src image.Image, b image.Rectangle) (*Document, error) {
	if b.Dx() <= 0 || b.Dy() <= 0 || int64(b.Dx())*int64(b.Dy()) > MaxPixels {
		return nil, errors.New("图片尺寸无效或超过 2400 万像素")
	}
	base := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(base, base.Bounds(), src, b.Min, draw.Src)
	return &Document{base: base, current: state{Crop: base.Bounds()}, revision: 1}, nil
}

// NewRegion discards pixels outside the selected region. Undo/reset cannot
// reveal the rest of the desktop after a region screenshot is accepted.
func NewRegion(src image.Image, rect image.Rectangle) (*Document, error) {
	if src == nil {
		return nil, errors.New("没有可编辑的图片")
	}
	rect = rect.Intersect(src.Bounds())
	if rect.Dx() < 2 || rect.Dy() < 2 {
		return nil, errors.New("截图区域至少为 2×2 像素")
	}
	return newDocument(src, rect)
}

func clone(s state) state {
	s.Marks = slices.Clone(s.Marks)
	// Points are immutable after commit. History shares them; edits copy on write.
	return s
}

func (d *Document) checkpoint() {
	d.undo = append(d.undo, clone(d.current))
	if len(d.undo) > 100 {
		d.undo = slices.Clone(d.undo[len(d.undo)-100:])
	}
	d.redo = nil
	d.revision++
}

func (d *Document) Revision() uint64        { return d.revision }
func (d *Document) Bounds() image.Rectangle { return d.current.Crop }
func (d *Document) CanUndo() bool           { return len(d.undo) > 0 }
func (d *Document) CanRedo() bool           { return len(d.redo) > 0 }
func (d *Document) Marks() []Mark {
	marks := clone(d.current).Marks
	for i := range marks {
		marks[i].Points = slices.Clone(marks[i].Points)
	}
	return marks
}

func (d *Document) MarkCount() int { return len(d.current.Marks) }

func (d *Document) MarkAt(index int) (Mark, bool) {
	if index < 0 || index >= d.MarkCount() {
		return Mark{}, false
	}
	m := d.current.Marks[index]
	m.Points = slices.Clone(m.Points)
	return m, true
}

func (m *Mark) prepare() error {
	if len(m.Points) == 0 || len(m.Points) > MaxPoints {
		return errors.New("笔画点数无效")
	}
	switch m.Kind {
	case Rectangle, Ellipse, Line, Arrow, Brush, Text, Number, Eraser, Mosaic:
	default:
		return errors.New("未知标注工具")
	}
	for _, p := range m.Points {
		if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
			return errors.New("标注坐标无效")
		}
	}
	if math.IsNaN(m.Width) || math.IsInf(m.Width, 0) || math.IsNaN(m.Size) || math.IsInf(m.Size, 0) {
		return errors.New("标注尺寸无效")
	}
	m.Width = min(max(m.Width, 1), 128)
	m.Size = min(max(m.Size, 8), 256)
	if len([]rune(m.Text)) > 2000 {
		return errors.New("标注文字最多 2000 字")
	}
	m.Points = slices.Clone(m.Points)
	return nil
}

func (d *Document) Add(m Mark) error {
	if d.MarkCount() >= MaxMarks {
		return errors.New("标注数量已达 500，请清理后继续")
	}
	if err := m.prepare(); err != nil {
		return err
	}
	if m.Kind == Number {
		m.Number = d.NextNumber()
	}
	d.checkpoint()
	d.current.Marks = append(d.current.Marks, m)
	return nil
}

// Replace commits a whole drag or text edit as one undoable change.
func (d *Document) Replace(index int, m Mark) error {
	if index < 0 || index >= d.MarkCount() || d.current.Marks[index].Kind != m.Kind {
		return errors.New("标注已更改，请重新选择")
	}
	if err := m.prepare(); err != nil {
		return err
	}
	old := d.current.Marks[index]
	m.Number = old.Number
	if old.Text == m.Text && old.Color == m.Color && old.Size == m.Size && old.Width == m.Width && slices.Equal(old.Points, m.Points) {
		return nil
	}
	d.checkpoint()
	d.current.Marks[index] = m
	return nil
}

func (d *Document) NextNumber() int {
	n := 0
	for _, m := range d.current.Marks {
		if m.Kind == Number {
			n++
		}
	}
	return n + 1
}

func (d *Document) SetCrop(rect image.Rectangle) error {
	rect = rect.Intersect(d.current.Crop)
	if rect.Dx() < 2 || rect.Dy() < 2 {
		return errors.New("选区至少为 2×2 像素")
	}
	d.checkpoint()
	d.current.Crop = rect
	return nil
}
func (d *Document) ResetCrop() {
	if d.current.Crop != d.base.Bounds() {
		d.checkpoint()
		d.current.Crop = d.base.Bounds()
	}
}

func (d *Document) Undo() {
	if !d.CanUndo() {
		return
	}
	d.redo = append(d.redo, clone(d.current))
	d.current = d.undo[len(d.undo)-1]
	d.undo = d.undo[:len(d.undo)-1]
	d.revision++
}
func (d *Document) Redo() {
	if !d.CanRedo() {
		return
	}
	d.undo = append(d.undo, clone(d.current))
	d.current = d.redo[len(d.redo)-1]
	d.redo = d.redo[:len(d.redo)-1]
	d.revision++
}
func (d *Document) Clear(inkOnly bool) {
	d.checkpoint()
	d.current.Marks = slices.DeleteFunc(slices.Clone(d.current.Marks), func(m Mark) bool { return !inkOnly || (m.Kind != Text && m.Kind != Number) })
}

func (d *Document) MoveMark(index int, delta Point) {
	if index < 0 || index >= len(d.current.Marks) {
		return
	}
	d.checkpoint()
	points := slices.Clone(d.current.Marks[index].Points)
	for i := range points {
		points[i].X += delta.X
		points[i].Y += delta.Y
	}
	d.current.Marks[index].Points = points
}

func (d *Document) EditText(index int, text string) {
	if index < 0 || index >= len(d.current.Marks) || len([]rune(text)) > 2000 {
		return
	}
	if k := d.current.Marks[index].Kind; k != Text && k != Number {
		return
	}
	d.checkpoint()
	d.current.Marks[index].Text = text
}

func (d *Document) Hit(p Point) int {
	// Search newest annotations first so overlapping marks remain selectable.
	for i := len(d.current.Marks) - 1; i >= 0; i-- {
		m := d.current.Marks[i]
		if m.Kind == Eraser || m.Kind == Mosaic {
			continue
		}
		r := m.Bounds()
		if image.Pt(int(p.X), int(p.Y)).In(r.Inset(-8)) {
			return i
		}
	}
	return -1
}

func (d *Document) DeleteMark(index int) {
	if index < 0 || index >= len(d.current.Marks) {
		return
	}
	d.checkpoint()
	d.current.Marks = slices.Delete(slices.Clone(d.current.Marks), index, index+1)
	n := 0
	for i := range d.current.Marks {
		if d.current.Marks[i].Kind == Number {
			n++
			d.current.Marks[i].Number = n
		}
	}
}

func (m Mark) Bounds() image.Rectangle {
	if len(m.Points) == 0 {
		return image.Rectangle{}
	}
	p := m.Points[0]
	x0, y0, x1, y1 := p.X, p.Y, p.X, p.Y
	for _, p := range m.Points {
		x0 = min(x0, p.X)
		y0 = min(y0, p.Y)
		x1 = max(x1, p.X)
		y1 = max(y1, p.Y)
	}
	if m.Kind == Text || m.Kind == Number {
		if m.Kind == Number {
			r := max(10, m.Size*0.65)
			x0, y0, x1, y1 = p.X-r, p.Y-r, p.X+r, p.Y+r
			if m.Text == "" {
				return image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1)), int(math.Ceil(y1)))
			}
			x1 = p.X + m.Size
		}
		lines := strings.Split(m.Text, "\n")
		width := 1
		for _, line := range lines {
			width = max(width, len([]rune(line)))
		}
		x1 += float64(width) * m.Size
		y1 = y0 + m.Size*1.3*float64(len(lines))
	}
	return image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1))+1, int(math.Ceil(y1))+1)
}

type Snapshot struct {
	base  *image.NRGBA
	state state
}

func (d *Document) Snapshot() Snapshot { return Snapshot{base: d.base, state: clone(d.current)} }

// Without returns a preview snapshot with the active mark lifted off the image.
func (d *Document) Without(index int) Snapshot {
	s := d.Snapshot()
	if index >= 0 && index < d.MarkCount() {
		s.state.Marks = slices.Delete(s.state.Marks, index, index+1)
	}
	return s
}
func (s Snapshot) Bounds() image.Rectangle { return s.state.Crop }

func (s Snapshot) Render(ctx context.Context) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.state.Marks) == 0 {
		out := image.NewNRGBA(image.Rectangle{Max: s.state.Crop.Size()})
		draw.Draw(out, out.Bounds(), s.base, s.state.Crop.Min, draw.Src)
		return out, ctx.Err()
	}
	b := s.base.Bounds()
	layer := image.NewNRGBA(b)
	for _, m := range s.state.Marks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		paint(layer, s.base, m)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := image.NewNRGBA(image.Rect(0, 0, s.state.Crop.Dx(), s.state.Crop.Dy()))
	draw.Draw(out, out.Bounds(), s.base, s.state.Crop.Min, draw.Src)
	draw.Draw(out, out.Bounds(), layer, s.state.Crop.Min, draw.Over)
	return out, nil
}
