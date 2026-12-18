package desktop

import (
	"context"
	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/ocr"
	"image"
	"strings"
)

type ocrSelection struct {
	lines        []ocr.Line
	result       *string
	start, end   int
	dragging     bool
	anchor, head int
	partial      bool
}

func (a *captureState) endReading() {
	if a.reading != nil {
		a.reading = nil
		a.result = ""
		a.status = ""
		a.cursor = ui.CursorCrosshair
	}
}
func (s *Shell) startReading(ctx context.Context, id uint64) {
	a := &s.capture
	a.resetCaptureInput()
	a.moveIndex = -1
	a.result = ""
	a.status = "正在本地识别…"
	doc, rev := a.doc, a.doc.Revision()
	s.d.Capture.Recognize(ctx, doc.Snapshot(), s.prefs.Capture, func(lines []ocr.Line, err error) {
		if s.closed || a.operation != id {
			return
		}
		a.busy = false
		if doc != a.doc || doc.Revision() != rev {
			return
		}
		if err != nil {
			a.status = err.Error()
			return
		}
		if len(lines) == 0 {
			a.status = "没有识别到文字"
			return
		}
		a.reading = &ocrSelection{lines: lines, result: &a.result}
		a.reading.all()
		a.hideToolbar = false
		a.cursor = ui.CursorText
		a.status = "单击选行，拖动选字 · Ctrl+C 复制 · Esc 退出识别"
		if lines[0].Box.Empty() {
			a.status = "文字识别完成 · Esc 退出识别"
		}
	})
}
func (r *ocrSelection) all() { r.start, r.end = 0, len(r.lines)-1; r.partial = false; r.selectLines() }
func cuts(l ocr.Line) []float32 {
	n := len([]rune(l.Text))
	if len(l.Cuts) == n+1 {
		return l.Cuts
	}
	v := make([]float32, n+1)
	for i := range v {
		v[i] = float32(i) / float32(max(1, n))
	}
	return v
}
func (r *ocrSelection) span(i int) (int, int) {
	first, last := 0, len([]rune(r.lines[i].Text))
	if !r.partial {
		return first, last
	}
	a, b, x, y := r.start, r.end, r.anchor, r.head
	if a > b || a == b && x > y {
		a, b, x, y = b, a, y, x
	}
	if i == a {
		first = x
	}
	if i == b {
		last = y + 1
	}
	return first, last
}
func (r *ocrSelection) selectLines() {
	var text []string
	for i := min(r.start, r.end); i <= max(r.start, r.end); i++ {
		first, last := r.span(i)
		text = append(text, string([]rune(r.lines[i].Text)[first:last]))
	}
	*r.result = strings.Join(text, "\n")
}
func (r *ocrSelection) pointer(ev ui.InputEvent, fit ui.Rect, b image.Rectangle) bool {
	if fit.W <= 0 || fit.H <= 0 {
		return false
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
	case ui.InputPointerMove, ui.InputPointerUp:
		if !r.dragging {
			return false
		}
	default:
		return false
	}
	p := image.Pt(int((ev.X-fit.X)*float32(b.Dx())/fit.W), int((ev.Y-fit.Y)*float32(b.Dy())/fit.H))
	for i, l := range r.lines {
		if !l.Box.Empty() && l.Text != "" && p.In(l.Box.Inset(-2)) {
			bounds := cuts(l)
			pos := float32(p.X-l.Box.Min.X) / float32(l.Box.Dx())
			ch := 0
			for ch < len(bounds)-2 && pos >= bounds[ch+1] {
				ch++
			}
			if ev.Kind == ui.InputPointerDown {
				r.start = i
				r.anchor = ch
				r.dragging = true
			}
			r.end = i
			r.head = ch
			r.partial = r.start != i || ch != r.anchor
			r.selectLines()
			break
		}
	}
	if ev.Kind == ui.InputPointerUp {
		r.dragging = false
	}
	return true
}
func (r *ocrSelection) paint(p *ui.Painter, fit ui.Rect, b image.Rectangle, accent ui.Color) {
	scale := fit.W / float32(b.Dx())
	for i, line := range r.lines {
		box := line.Box
		if box.Empty() {
			continue
		}
		rect := ui.Rect{X: fit.X + float32(box.Min.X)*scale, Y: fit.Y + float32(box.Min.Y)*scale, W: float32(box.Dx()) * scale, H: float32(box.Dy()) * scale}
		if i >= min(r.start, r.end) && i <= max(r.start, r.end) {
			first, last := r.span(i)
			bounds := cuts(line)
			highlight := rect
			highlight.X += rect.W * bounds[first]
			highlight.W = rect.W * (bounds[last] - bounds[first])
			p.Fill(highlight, accent.Alpha(.28), 2)
		}
		p.Stroke(rect, accent, 2, 1)
	}
}
