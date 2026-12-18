package desktop

import (
	"context"
	"fmt"
	"image"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
)

type markDrag struct {
	original capture.Mark
	start    capture.Point
	edges    int
}

type markPreview struct {
	bitmap *ui.Bitmap
	cancel context.CancelFunc
}

// Render once per drag, never per pointer sample. The live vector is painted
// above the remaining annotations until the replacement is committed.
func (s *Shell) liftSelectedMark() {
	a := &s.capture
	if a.lift != nil || a.moveIndex < 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	preview := &markPreview{cancel: cancel}
	a.lift = preview
	snap, dispatch := a.doc.Without(a.moveIndex), s.d.Dispatch
	go func() {
		defer cancel()
		img, err := snap.Render(ctx)
		if err != nil {
			return
		}
		dispatch(func() {
			if !s.closed && a.lift == preview {
				preview.bitmap = ui.NewBitmap(img)
			}
		})
	}()
}

func (a *captureState) resetCaptureInput() {
	a.endReading()
	if a.lift != nil {
		a.lift.cancel()
	}
	a.drag, a.gesture, a.lift, a.edit = nil, nil, nil, nil
	a.cursor = ui.CursorCrosshair
	if a.tool == capture.Text {
		a.cursor = ui.CursorText
	}
}

func (s *Shell) selectCaptureTool(k capture.Kind) {
	a := &s.capture
	if !s.commitCaption() {
		return
	}
	a.tool, a.moveIndex = k, -1
	a.status = ""
	a.resetCaptureInput()
}

func (a *captureState) textStyle() bool {
	if a.edit != nil || a.tool == capture.Text || a.tool == capture.Number {
		return true
	}
	if a.moveIndex >= 0 && a.doc != nil {
		m, _ := a.doc.MarkAt(a.moveIndex)
		return m.Kind == capture.Text || m.Kind == capture.Number
	}
	return false
}

func (s *Shell) applyMarkStyle() {
	a := &s.capture
	if a.doc == nil || a.reading != nil || a.busy || a.edit != nil || a.drag != nil || a.moveIndex < 0 {
		return
	}
	m, ok := a.doc.MarkAt(a.moveIndex)
	col, err := parseColor(a.color)
	if !ok || err != nil {
		return
	}
	m.Color = col
	if m.Kind == capture.Text || m.Kind == capture.Number {
		m.Size = float64(a.fontSize)
	} else {
		m.Width = float64(a.width)
	}
	rev := a.doc.Revision()
	if err := a.doc.Replace(a.moveIndex, m); err != nil {
		a.status = err.Error()
		return
	}
	if a.doc.Revision() != rev {
		s.requestCaptureRender()
	}
}

func (s *Shell) changeCaptureHistory(action string) {
	a := &s.capture
	if a.doc == nil || a.busy {
		return
	}
	a.resetCaptureInput()
	a.moveIndex = -1
	switch action {
	case "undo":
		a.doc.Undo()
	case "redo":
		a.doc.Redo()
	case "clear", "clearAll":
		a.doc.Clear(action == "clear")
	case "resetCrop":
		a.doc.ResetCrop()
	}
	s.requestCaptureRender()
}

func (s *Shell) deleteSelectedMark() {
	a := &s.capture
	if a.doc == nil || a.busy || a.moveIndex < 0 {
		return
	}
	a.resetCaptureInput()
	a.doc.DeleteMark(a.moveIndex)
	a.moveIndex = -1
	s.requestCaptureRender()
}

func resizable(k capture.Kind) bool { return k == capture.Ellipse || k == capture.Rectangle }

func markBox(m capture.Mark, fit ui.Rect, b image.Rectangle) ui.Rect {
	scale := fit.W / float32(b.Dx())
	r := m.Bounds()
	x, y, w, h := float32(r.Min.X), float32(r.Min.Y), float32(r.Dx()), float32(r.Dy())
	if resizable(m.Kind) {
		a, z := m.Points[0], m.Points[len(m.Points)-1]
		x, y = float32(min(a.X, z.X)), float32(min(a.Y, z.Y))
		w, h = float32(math.Abs(z.X-a.X)), float32(math.Abs(z.Y-a.Y))
	}
	return ui.Rect{X: fit.X + (x-float32(b.Min.X))*scale, Y: fit.Y + (y-float32(b.Min.Y))*scale, W: w * scale, H: h * scale}
}

func (a *captureState) hitMark(point capture.Point, fit ui.Rect, ev ui.InputEvent) (int, int) {
	if a.moveIndex >= 0 {
		if m, ok := a.doc.MarkAt(a.moveIndex); ok && resizable(m.Kind) && len(m.Points) == 2 {
			hit := boxHit(markBox(m, fit, a.doc.Bounds()), ev.X, ev.Y)
			if hit > 0 {
				return a.moveIndex, hit
			}
		}
	}
	if a.tool != capture.Move && !resizable(a.tool) && a.tool != capture.Text && a.tool != capture.Number {
		return -1, 0
	}
	i := a.doc.Hit(point)
	if i >= 0 {
		m, _ := a.doc.MarkAt(i)
		if a.tool == capture.Move || m.Kind == a.tool {
			return i, moveBox
		}
	}
	return -1, 0
}

func (s *Shell) capturePointer(ev ui.InputEvent, fit ui.Rect) bool {
	a := &s.capture
	if ev.Kind == ui.InputPointerUp && ev.Canceled {
		if a.drag != nil || a.gesture != nil {
			a.resetCaptureInput()
		}
		return true
	}
	if a.busy || a.doc == nil || fit.W <= 0 || fit.H <= 0 || a.bitmap == nil || a.renderedBounds != a.doc.Bounds() {
		return false
	}
	b := a.doc.Bounds()
	scale := float64(fit.W) / float64(b.Dx())
	point := capture.Point{X: float64(b.Min.X) + float64(min(max(ev.X-fit.X, 0), fit.W))/scale, Y: float64(b.Min.Y) + float64(min(max(ev.Y-fit.Y, 0), fit.H))/scale}
	inside := ev.X >= fit.X && ev.Y >= fit.Y && ev.X <= fit.X+fit.W && ev.Y <= fit.Y+fit.H
	switch ev.Kind {
	case ui.InputScroll:
		step := 2
		if ev.DY > 0 {
			step = -step
		}
		if a.textStyle() {
			a.fontSize = min(256, max(8, a.fontSize+step))
		} else {
			a.width = min(128, max(1, a.width+step))
		}
		s.applyMarkStyle()
		return true
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		if a.edit != nil {
			s.commitCaption()
			return true
		}
		if !inside {
			return false
		}

		index, edges := a.hitMark(point, fit, ev)
		a.moveIndex = index
		if index >= 0 {
			m, _ := a.doc.MarkAt(index)
			a.color = fmt.Sprintf("#%02X%02X%02X", m.Color.R, m.Color.G, m.Color.B)
			if m.Kind == capture.Text || m.Kind == capture.Number {
				a.fontSize = int(m.Size)
			} else {
				a.width = int(m.Width)
			}
			a.drag = &markDrag{original: m, start: point, edges: edges}
			a.cursor = boxCursor(edges)
			return true
		}
		if a.tool == capture.Move {
			return true
		}
		col, err := parseColor(a.color)
		if err != nil {
			a.status = err.Error()
			return true
		}
		m := &capture.Mark{Kind: a.tool, Points: []capture.Point{point}, Color: col, Width: float64(a.width), Size: float64(a.fontSize)}
		if m.Kind == capture.Mosaic && m.Width < 8 {
			m.Width = 12
		}
		if m.Kind == capture.Eraser && m.Width < 8 {
			m.Width = 32
		}
		if m.Kind == capture.Number {
			m.Number = a.doc.NextNumber()
		}
		a.gesture = m
		return true
	case ui.InputPointerMove, ui.InputPointerUp:
		if a.drag != nil {
			s.dragMark(point, scale, ev.Kind == ui.InputPointerUp)
			return true
		}
		if a.gesture == nil {
			if ev.Kind != ui.InputPointerMove || a.edit != nil {
				return false
			}
			_, edges := a.hitMark(point, fit, ev)
			cursor := boxCursor(edges)
			if edges == 0 && a.tool == capture.Text {
				cursor = ui.CursorText
			}
			changed := a.cursor != cursor
			a.cursor = cursor
			return changed
		}
		if ev.Mods&ui.Shift != 0 && resizable(a.gesture.Kind) {
			start := a.gesture.Points[0]
			dx, dy := point.X-start.X, point.Y-start.Y
			side := min(math.Abs(dx), math.Abs(dy))
			point = capture.Point{X: start.X + math.Copysign(side, dx), Y: start.Y + math.Copysign(side, dy)}
		}
		s.updateGesture(point)
		if ev.Kind == ui.InputPointerUp {
			s.finishGesture(scale, ev.Mods&ui.Shift != 0)
		}
		return true
	}
	return false
}

func (s *Shell) finishGesture(scale float64, shift bool) {
	a := &s.capture
	m := *a.gesture
	a.gesture = nil
	b := a.doc.Bounds()
	first, last := m.Points[0], m.Points[len(m.Points)-1]
	dx, dy := math.Abs(first.X-last.X)*scale, math.Abs(first.Y-last.Y)*scale
	if m.Kind == capture.Text {
		s.beginCaption(m, -1)
		return
	}
	if m.Kind == capture.Ellipse && max(dx, dy) < 3 {
		w, h := min(84/scale, float64(b.Dx())), min(48/scale, float64(b.Dy()))
		if shift {
			w = min(h, w)
			h = w
		}
		x, y := min(max(first.X-w/2, float64(b.Min.X)), float64(b.Max.X)-w), min(max(first.Y-h/2, float64(b.Min.Y)), float64(b.Max.Y)-h)
		m.Points = []capture.Point{{X: x, Y: y}, {X: x + w, Y: y + h}}
	} else if (resizable(m.Kind) || m.Kind == capture.Crop) && min(dx, dy) < 2 || (m.Kind == capture.Line || m.Kind == capture.Arrow) && max(dx, dy) < 2 {
		return
	}
	var err error
	if m.Kind == capture.Crop {
		err = a.doc.SetCrop(image.Rect(int(math.Floor(min(first.X, last.X))), int(math.Floor(min(first.Y, last.Y))), int(math.Ceil(max(first.X, last.X))), int(math.Ceil(max(first.Y, last.Y)))))
	} else {
		err = a.doc.Add(m)
		if err == nil && (resizable(m.Kind) || m.Kind == capture.Number) {
			a.moveIndex = a.doc.MarkCount() - 1
		}
	}
	if err != nil {
		a.status = err.Error()
		return
	}
	s.requestCaptureRender()
}

func (s *Shell) dragMark(point capture.Point, scale float64, release bool) {
	a := &s.capture
	d := a.drag
	dx, dy := point.X-d.start.X, point.Y-d.start.Y
	if math.Hypot(dx, dy)*scale < 2 && a.gesture == nil {
		if release {
			a.drag = nil
			if d.original.Kind == capture.Text || d.original.Kind == capture.Number {
				s.beginCaption(d.original, a.moveIndex)
			}
		}
		return
	}
	if a.gesture == nil {
		m, _ := a.doc.MarkAt(a.moveIndex)
		a.gesture = &m
		if !release {
			s.liftSelectedMark()
		}
	}
	m := a.gesture
	b := a.doc.Bounds()
	if d.edges == moveBox {
		r := d.original.Bounds()
		dx = min(max(dx, float64(min(0, b.Min.X-r.Min.X))), float64(max(0, b.Max.X-r.Max.X+1)))
		dy = min(max(dy, float64(min(0, b.Min.Y-r.Min.Y))), float64(max(0, b.Max.Y-r.Max.Y+1)))
		for i, p := range d.original.Points {
			m.Points[i] = capture.Point{X: p.X + dx, Y: p.Y + dy}
		}
	} else {
		p, q := d.original.Points[0], d.original.Points[1]
		x, y, x2, y2 := min(p.X, q.X), min(p.Y, q.Y), max(p.X, q.X), max(p.Y, q.Y)
		if d.edges&leftEdge != 0 {
			x = max(float64(b.Min.X), min(x+dx, x2-2))
		}
		if d.edges&rightEdge != 0 {
			x2 = min(float64(b.Max.X), max(x2+dx, x+2))
		}
		if d.edges&topEdge != 0 {
			y = max(float64(b.Min.Y), min(y+dy, y2-2))
		}
		if d.edges&bottomEdge != 0 {
			y2 = min(float64(b.Max.Y), max(y2+dy, y+2))
		}
		m.Points[0], m.Points[1] = capture.Point{X: x, Y: y}, capture.Point{X: x2, Y: y2}
	}
	if release {
		a.resetCaptureInput()
		if err := a.doc.Replace(a.moveIndex, *m); err != nil {
			a.status = err.Error()
			return
		}
		s.requestCaptureRender()
	}
}
