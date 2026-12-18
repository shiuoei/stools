package desktop

import (
	"fmt"
	"image"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/settings"
)

// A rectangle is adjustable only before the region is accepted. The selection
// view owns no image data beyond the bitmap supplied for this frame.
type CaptureSelection struct {
	Rect        image.Rectangle
	start       image.Point
	original    image.Rectangle
	drag, hover int
	dragging    bool
	hidden      bool
}

const (
	leftEdge = 1 << iota
	rightEdge
	topEdge
	bottomEdge
	moveBox = -1
)

func boxHit(r ui.Rect, x, y float32) int {
	dx, dy := x-r.X, y-r.Y
	if dx < -6 || dy < -6 || dx > r.W+6 || dy > r.H+6 {
		return 0
	}
	hit := 0
	if dx <= min(6, r.W/3) {
		hit |= leftEdge
	} else if dx >= r.W-min(6, r.W/3) {
		hit |= rightEdge
	}
	if dy <= min(6, r.H/3) {
		hit |= topEdge
	} else if dy >= r.H-min(6, r.H/3) {
		hit |= bottomEdge
	}
	if hit == 0 {
		return moveBox
	}
	return hit
}

func boxCursor(hit int) ui.Cursor {
	switch hit {
	case moveBox:
		return ui.CursorMove
	case leftEdge, rightEdge:
		return ui.CursorResizeEW
	case topEdge, bottomEdge:
		return ui.CursorResizeNS
	case leftEdge | topEdge, rightEdge | bottomEdge:
		return ui.CursorResizeNWSE
	case leftEdge | bottomEdge, rightEdge | topEdge:
		return ui.CursorResizeNESW
	}
	return ui.CursorCrosshair
}

func drawSelectionBox(p *ui.Painter, r ui.Rect, accent ui.Color, handles bool) {
	p.Stroke(r, accent, 0, 1)
	if !handles {
		return
	}
	for i := 0; i <= 2; i++ {
		for j := 0; j <= 2; j++ {
			if i == 1 && j == 1 {
				continue
			}
			h := ui.Rect{X: r.X + r.W*float32(i)/2 - 3, Y: r.Y + r.H*float32(j)/2 - 3, W: 6, H: 6}
			p.Fill(h, ui.Hex("#FFFFFF"), 1)
			p.Stroke(h, accent, 1, 1)
		}
	}
}

func selectionBox(r image.Rectangle) ui.Rect {
	return ui.Rect{X: float32(r.Min.X), Y: float32(r.Min.Y), W: float32(r.Dx()), H: float32(r.Dy())}
}

func (s *CaptureSelection) pointer(ev ui.InputEvent, view image.Point) bool {
	p := image.Pt(min(view.X, max(0, int(math.Round(float64(ev.X))))), min(view.Y, max(0, int(math.Round(float64(ev.Y))))))
	hit := 0
	if !s.Rect.Empty() {
		hit = boxHit(selectionBox(s.Rect), ev.X, ev.Y)
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		s.start, s.original, s.drag, s.dragging = p, s.Rect, hit, true
	case ui.InputPointerMove, ui.InputPointerUp:
		if !s.dragging {
			changed := s.hover != hit
			s.hover = hit
			return changed
		}
		if ev.Canceled {
			s.Rect, s.dragging = s.original, false
			return true
		}
		r, d := s.original, p.Sub(s.start)
		switch s.drag {
		case 0:
			r = image.Rect(s.start.X, s.start.Y, p.X, p.Y)
		case moveBox:
			r = r.Add(image.Pt(min(max(d.X, -r.Min.X), view.X-r.Max.X), min(max(d.Y, -r.Min.Y), view.Y-r.Max.Y)))
		default:
			if s.drag&leftEdge != 0 {
				r.Min.X = min(max(0, r.Min.X+d.X), r.Max.X-2)
			}
			if s.drag&rightEdge != 0 {
				r.Max.X = max(min(view.X, r.Max.X+d.X), r.Min.X+2)
			}
			if s.drag&topEdge != 0 {
				r.Min.Y = min(max(0, r.Min.Y+d.Y), r.Max.Y-2)
			}
			if s.drag&bottomEdge != 0 {
				r.Max.Y = max(min(view.Y, r.Max.Y+d.Y), r.Min.Y+2)
			}
		}
		s.Rect = r
		if ev.Kind == ui.InputPointerUp {
			s.dragging = false
			if r.Dx() < 2 || r.Dy() < 2 {
				s.Rect = s.original
			}
		}
	default:
		return false
	}
	return true
}

// Pixels rounds inward at fractional scale so accepted regions include no
// neighbouring desktop pixels.
func (s *CaptureSelection) Pixels(view image.Point, bounds image.Rectangle) image.Rectangle {
	r := s.Rect
	if r.Empty() || view.X <= 0 || view.Y <= 0 {
		return image.Rectangle{}
	}
	return image.Rectangle{
		Min: image.Pt((r.Min.X*bounds.Dx()+view.X-1)/view.X, (r.Min.Y*bounds.Dy()+view.Y-1)/view.Y),
		Max: image.Pt(r.Max.X*bounds.Dx()/view.X, r.Max.Y*bounds.Dy()/view.Y),
	}.Add(bounds.Min).Intersect(bounds)
}

func (s *CaptureSelection) View(c *ui.Context, bitmap *ui.Bitmap, bounds image.Rectangle, prefs *settings.Preferences, accepting bool, accept func(image.Rectangle, image.Rectangle, string), cancel func()) {
	w, h := c.Size()
	view := image.Pt(int(w), int(h))
	dark := c.Theme().Dark
	if prefs != nil && prefs.Theme != "system" {
		dark = prefs.Theme == "dark"
	}
	p := palette(dark)
	p.Theme = *p.Theme.WithPreferences(c.Preferences())
	c.SetTheme(&p.Theme)
	submit := func(action string) {
		if accepting || s.dragging {
			return
		}
		if s.Rect.Empty() {
			s.Rect = image.Rectangle{Max: view}
		}
		pixels := s.Pixels(view, bounds)
		if pixels.Dx() >= 2 && pixels.Dy() >= 2 {
			accept(s.Rect, pixels, action)
		}
	}
	c.OnWindowShortcut(0, ui.KeyEscape, cancel)
	ui.Box(c).Fill().Children(func() {
		cursor := boxCursor(s.hover)
		if s.dragging {
			cursor = boxCursor(s.drag)
		}
		ui.Box(c.Key("capture-selection")).Fill().Focusable().AutoFocus().Cursor(cursor).Label("截图选区").Draw(func(pt *ui.Painter, r ui.Rect) {
			pt.Image(bitmap, r, ui.FillBox)
			shade := ui.RGBA(0, 0, 0, .4)
			q := selectionBox(s.Rect)
			if s.Rect.Empty() {
				pt.Fill(r, shade, 0)
				pt.Fill(ui.Rect{X: 20, Y: 20, W: 370, H: 38}, ui.RGBA(0, 0, 0, .8), 8)
				pt.Text(32, 30, "拖动选择区域 · Enter 截取整屏 · Esc 取消", 14, ui.Hex("#FFFFFF"))
				return
			}
			pt.Fill(ui.Rect{W: w, H: q.Y}, shade, 0)
			pt.Fill(ui.Rect{Y: q.Y + q.H, W: w, H: max(0, h-q.Y-q.H)}, shade, 0)
			pt.Fill(ui.Rect{Y: q.Y, W: q.X, H: q.H}, shade, 0)
			pt.Fill(ui.Rect{X: q.X + q.W, Y: q.Y, W: max(0, w-q.X-q.W), H: q.H}, shade, 0)
			drawSelectionBox(pt, q, p.Theme.Accent, !accepting)
			pixels := s.Pixels(view, bounds)
			x, y := max(0, min(w-150, q.X)), q.Y-28
			if y < 0 || (!s.dragging && q.Y+q.H+76 > h-8 && q.Y >= 84) {
				y = min(h-24, q.Y+5)
			}
			pt.Fill(ui.Rect{X: x, Y: y, W: 150, H: 24}, ui.RGBA(0, 0, 0, .8), 4)
			pt.Text(x+8, y+4, fmt.Sprintf("%d × %d 像素", pixels.Dx(), pixels.Dy()), 12, ui.Hex("#FFFFFF"))
		}).HandleInput(func(ev ui.InputEvent) bool {
			if accepting || !s.pointer(ev, view) {
				return false
			}
			if ev.Kind == ui.InputPointerUp && !ev.Canceled && !s.Rect.Empty() && prefs == nil {
				submit("")
			}
			return true
		})
		if accepting || s.dragging {
			return
		}
		if s.Rect.Empty() || prefs == nil {
			c.OnWindowShortcut(0, ui.KeyEnter, func() { submit("") })
			return
		}
		for action, chords := range bindingsFor(prefs.Capture) {
			for _, chord := range strings.Split(chords, "|") {
				mods, key, ok := parseShortcut(chord)
				if !ok || key == ui.KeyEscape {
					continue
				}
				c.OnWindowShortcut(mods, key, func() {
					switch action {
					case "close":
						cancel()
					case "toolbar":
						s.hidden = !s.hidden
					case "move", "undo", "redo", "clear", "clearAll", "randomColor":
						return
					default:
						submit(action)
					}
				})
			}
		}
		if s.hidden {
			return
		}
		bar, panel := quickToolbarRect(view, s.Rect, 28)
		quickBar(c, bar, p, func() {
			quickTools(c, p, prefs.Capture.HiddenTools, capture.Move, false, func(k capture.Kind) {
				if k != capture.Move {
					submit(string(k))
				}
			})
			quickActions(c, p, nil, submit, cancel)
		})
		ui.Row(c).Absolute().Left(float32(panel.Min.X)).Top(float32(panel.Min.Y)).Size(float32(panel.Dx()), float32(panel.Dy())).Padding(3, 8).Background(p.Theme.Surface).Radius(6).Children(func() {
			ui.Text(c, "拖动内部移动选区，拖动边角调整大小 · 选择工具开始标注 · Enter 复制并完成").FontSize(12).TextColor(p.Theme.TextMuted).SingleLine()
		})
	})
}
