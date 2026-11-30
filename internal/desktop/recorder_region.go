package desktop

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

// RecordingRegionEditor is owned by the selection window's main thread.
type RecordingRegionEditor struct {
	source             recorder.Source
	width, height      int
	dark               bool
	region             recorder.Region
	x, y, w, h         string
	start              ui.Point
	original           image.Rectangle
	dragging, finished bool
	edges              int // -1 moves, zero draws a new rectangle
	hover              int
	status             string
	done               func(image.Rectangle)
	canvas             ui.Handle
}

func NewRecordingRegionEditor(source recorder.Source, width, height int, dark bool, done func(image.Rectangle)) *RecordingRegionEditor {
	return &RecordingRegionEditor{source: source, width: width, height: height, dark: dark, region: recorder.Region{Width: source.Width, Height: source.Height}, done: done, status: "拖动框选；拖动内部移动，边角缩放；Enter 确认，Esc 取消"}
}

func (e *RecordingRegionEditor) finish(accept bool) {
	if e.finished || accept && e.region.Rect.Empty() {
		return
	}
	e.finished = true
	q := e.region.Rect
	if !accept {
		q = image.Rectangle{}
	}
	e.done(q)
}

func (e *RecordingRegionEditor) sync() {
	q := e.region.Rect
	e.x, e.y, e.w, e.h = strconv.Itoa(q.Min.X), strconv.Itoa(q.Min.Y), strconv.Itoa(q.Dx()), strconv.Itoa(q.Dy())
}

func (e *RecordingRegionEditor) applyFields() bool {
	if e.region.Rect.Empty() {
		return false
	}
	var values [4]int
	for i, text := range []string{e.x, e.y, e.w, e.h} {
		v, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			e.status = "请输入整数坐标及宽高；Enter 应用数值"
			return false
		}
		values[i] = v
	}
	x, y, w, h := values[0], values[1], values[2], values[3]
	if x < 0 || y < 0 || x > e.source.Width-2 || y > e.source.Height-2 || w < 2 || h < 2 {
		e.status = "坐标须在显示器内，宽高至少为 2 像素"
		return false
	}
	w, h = min(w, e.source.Width-x), min(h, e.source.Height-y)
	if err := e.region.Set(image.Rect(x, y, x+w, y+h)); err != nil {
		e.status = err.Error()
		return false
	}
	e.sync()
	e.status = "数值已应用；Enter 确认，Esc 取消；方向键移动"
	return true
}

func (e *RecordingRegionEditor) logical() ui.Rect {
	q := e.region.Rect
	sx, sy := float32(e.width)/float32(e.source.Width), float32(e.height)/float32(e.source.Height)
	return ui.Rect{X: float32(q.Min.X) * sx, Y: float32(q.Min.Y) * sy, W: float32(q.Dx()) * sx, H: float32(q.Dy()) * sy}
}

func (e *RecordingRegionEditor) hit(p ui.Point) int {
	if e.region.Rect.Empty() {
		return 0
	}
	r := e.logical()
	if p.X < r.X-6 || p.Y < r.Y-6 || p.X > r.X+r.W+6 || p.Y > r.Y+r.H+6 {
		return 0
	}
	mask := 0
	if math.Abs(float64(p.X-r.X)) <= 6 {
		mask |= recorder.EdgeLeft
	} else if math.Abs(float64(p.X-r.X-r.W)) <= 6 {
		mask |= recorder.EdgeRight
	}
	if math.Abs(float64(p.Y-r.Y)) <= 6 {
		mask |= recorder.EdgeTop
	} else if math.Abs(float64(p.Y-r.Y-r.H)) <= 6 {
		mask |= recorder.EdgeBottom
	}
	if mask != 0 {
		return mask
	}
	return -1
}

func (e *RecordingRegionEditor) pointer(event ui.InputEvent) bool {
	p := ui.Point{X: min(max(0, event.X), float32(e.width)), Y: min(max(0, event.Y), float32(e.height))}
	switch event.Kind {
	case ui.InputPointerDown:
		if event.Button != 0 {
			return false
		}
		e.start, e.original, e.edges, e.dragging = p, e.region.Rect, e.hit(p), true
		return true
	case ui.InputPointerMove, ui.InputPointerUp:
		if !e.dragging {
			hit := e.hit(p)
			changed := hit != e.hover
			e.hover = hit
			return changed
		}
		if event.Canceled {
			e.region.Rect = e.original
			e.dragging = false
			e.sync()
			return true
		}
		e.region.Rect = e.original
		dx := int(math.Round(float64(p.X-e.start.X) * float64(e.source.Width) / float64(e.width)))
		dy := int(math.Round(float64(p.Y-e.start.Y) * float64(e.source.Height) / float64(e.height)))
		if e.edges == -1 {
			e.region.Move(dx, dy)
		} else if e.edges != 0 {
			e.region.Resize(e.edges, dx, dy)
		} else {
			q, err := recorder.RegionFromPoints(float64(e.start.X), float64(e.start.Y), float64(p.X), float64(p.Y), e.width, e.height, e.source)
			if err == nil {
				e.region.Rect = q
			} else {
				e.region.Rect = image.Rectangle{}
			}
		}
		e.sync()
		if event.Kind == ui.InputPointerUp {
			e.dragging = false
		}
		return true
	}
	return false
}

func (e *RecordingRegionEditor) View(c *ui.Context) {
	c.SetTheme(RecorderTheme(e.dark))
	c.Root().Background(ui.Transparent)
	ui.Box(c).Fill().Children(func() {
		cursor := ui.CursorCrosshair
		hit := e.hover
		if e.dragging {
			hit = e.edges
		}
		switch hit {
		case -1:
			cursor = ui.CursorMove
		case recorder.EdgeLeft, recorder.EdgeRight:
			cursor = ui.CursorResizeEW
		case recorder.EdgeTop, recorder.EdgeBottom:
			cursor = ui.CursorResizeNS
		case recorder.EdgeLeft | recorder.EdgeTop, recorder.EdgeRight | recorder.EdgeBottom:
			cursor = ui.CursorResizeNWSE
		case recorder.EdgeLeft | recorder.EdgeBottom, recorder.EdgeRight | recorder.EdgeTop:
			cursor = ui.CursorResizeNESW
		}
		canvas := ui.Box(c.Key("region-canvas")).Fill().Focusable().AutoFocus().Bind(&e.canvas).Cursor(cursor).Label("录屏区域选区")
		canvas.Draw(func(p *ui.Painter, r ui.Rect) {
			q := e.logical()
			shade := ui.RGBA(0, 0, 0, .35)
			if e.region.Rect.Empty() {
				p.Fill(r, shade, 0)
			} else {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: q.Y}, shade, 0)
				p.Fill(ui.Rect{X: r.X, Y: r.Y + q.Y + q.H, W: r.W, H: max(0, r.H-q.Y-q.H)}, shade, 0)
				p.Fill(ui.Rect{X: r.X, Y: r.Y + q.Y, W: q.X, H: q.H}, shade, 0)
				p.Fill(ui.Rect{X: r.X + q.X + q.W, Y: r.Y + q.Y, W: max(0, r.W-q.X-q.W), H: q.H}, shade, 0)
				q.X += r.X
				q.Y += r.Y
				p.Stroke(q, c.Theme().Accent, 0, 2)
				for _, point := range []ui.Point{{X: q.X, Y: q.Y}, {X: q.X + q.W/2, Y: q.Y}, {X: q.X + q.W, Y: q.Y}, {X: q.X, Y: q.Y + q.H/2}, {X: q.X + q.W, Y: q.Y + q.H/2}, {X: q.X, Y: q.Y + q.H}, {X: q.X + q.W/2, Y: q.Y + q.H}, {X: q.X + q.W, Y: q.Y + q.H}} {
					p.Fill(ui.Rect{X: point.X - 3, Y: point.Y - 3, W: 6, H: 6}, c.Theme().Accent, 1)
				}
			}
		}).HandleInput(e.pointer)
		move := func(dx, dy int) { e.region.Move(dx, dy); e.sync() }
		for _, step := range []struct {
			mods   ui.Modifiers
			pixels int
		}{{0, 1}, {ui.Shift, 10}} {
			e.canvas.OnShortcut(c, step.mods, ui.KeyLeft, func() { move(-step.pixels, 0) })
			e.canvas.OnShortcut(c, step.mods, ui.KeyRight, func() { move(step.pixels, 0) })
			e.canvas.OnShortcut(c, step.mods, ui.KeyUp, func() { move(0, -step.pixels) })
			e.canvas.OnShortcut(c, step.mods, ui.KeyDown, func() { move(0, step.pixels) })
		}
		e.canvas.OnShortcut(c, 0, ui.KeyEnter, func() {
			if e.applyFields() {
				e.finish(true)
			}
		})
		top := float32(16)
		if !e.region.Rect.Empty() && e.logical().Y < 180 {
			top = max(16, float32(e.height)-162)
		}
		ui.Column(c.Key("region-toolbar")).Absolute().Left(16).Top(top).Width(min(590, float32(e.width)-32)).Padding(12).Gap(8).Background(c.Theme().Surface).Border(1, c.Theme().Border).Radius(10).Children(func() {
			ui.Text(c, e.status).FontSize(12).SingleLine().Ellipsis("…")
			ui.Row(c).Gap(6).Children(func() {
				ui.Text(c, "X")
				ui.TextInput(c, &e.x).Width(88).Label("选区 X").Disabled(e.region.Rect.Empty()).OnSubmit(func() { e.applyFields() })
				ui.Text(c, "Y")
				ui.TextInput(c, &e.y).Width(88).Label("选区 Y").Disabled(e.region.Rect.Empty()).OnSubmit(func() { e.applyFields() })
				ui.Text(c, "宽")
				ui.TextInput(c, &e.w).Width(88).Label("选区宽度").Disabled(e.region.Rect.Empty()).OnSubmit(func() { e.applyFields() })
				ui.Text(c, "高")
				ui.TextInput(c, &e.h).Width(88).Label("选区高度").Disabled(e.region.Rect.Empty()).OnSubmit(func() { e.applyFields() })
			})
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, fmt.Sprintf("%d × %d 像素 · 方向键移动，Shift 加速", e.region.Rect.Dx(), e.region.Rect.Dy())).FontSize(11).Grow(1)
				ui.PrimaryButton(c, "确认录制区域").Disabled(e.region.Rect.Empty()).OnClick(func() {
					if e.applyFields() {
						e.finish(true)
					}
				})
				ui.Button(c, "取消选区").OnClick(func() { e.finish(false) })
			})
		})
	})
	c.OnShortcut(0, ui.KeyEscape, func() { e.finish(false) })
}
