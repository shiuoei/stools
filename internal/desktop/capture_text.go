package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
)

type captionEdit struct {
	mark  capture.Mark
	index int
	text  string
	err   string
}

func (s *Shell) beginCaption(m capture.Mark, index int) {
	a := &s.capture
	a.edit = &captionEdit{mark: m, index: index, text: m.Text}
	if index >= 0 {
		s.liftSelectedMark()
	}
}

func (s *Shell) commitCaption() bool {
	a := &s.capture
	e := a.edit
	if e == nil {
		return true
	}
	m := e.mark
	m.Text = e.text
	if strings.TrimSpace(m.Text) == "" && m.Kind == capture.Text {
		a.resetCaptureInput()
		return true
	}
	col, err := parseColor(a.color)
	if err == nil {
		m.Color, m.Size = col, float64(a.fontSize)
		if m.Kind == capture.Text && (e.index < 0 || m.Text != e.mark.Text || m.Size != e.mark.Size) {
			// Keep short captions visible even when placed against a screen edge.
			b, r := a.doc.Bounds(), m.Bounds()
			m.Points[0].X = max(float64(b.Min.X), m.Points[0].X-float64(max(0, r.Max.X-b.Max.X)))
			m.Points[0].Y = max(float64(b.Min.Y), m.Points[0].Y-float64(max(0, r.Max.Y-b.Max.Y)))
		}
		if e.index >= 0 {
			err = a.doc.Replace(e.index, m)
		} else {
			err = a.doc.Add(m)
		}
	}
	if err != nil {
		e.err = err.Error()
		return false
	}
	a.moveIndex = e.index
	if e.index < 0 {
		a.moveIndex = a.doc.MarkCount() - 1
	}
	a.resetCaptureInput()
	s.requestCaptureRender()
	return true
}

func (s *Shell) captionInput(c *ui.Context, p Palette) {
	a := &s.capture
	e := a.edit
	r, b := a.canvas.Bounds(c), a.doc.Bounds()
	fit := imageFit(r.W, r.H, b)
	scale := fit.W / float32(b.Dx())
	at := e.mark.Points[0]
	x, y := r.X+fit.X+float32(at.X-float64(b.Min.X))*scale, r.Y+fit.Y+float32(at.Y-float64(b.Min.Y))*scale
	if e.mark.Kind == capture.Number {
		x += float32(a.fontSize) * scale
	}
	w, h := c.Size()
	size := min(48, max(14, float32(a.fontSize)*scale))
	width := min(w-16, max(210, min(480, r.X+fit.X+fit.W-x)))
	height := min(200, 16+size*1.5*float32(1+strings.Count(e.text, "\n")))
	x, y = max(8, min(x-8, w-width-8)), max(8, min(y-6, h-height-8))
	if fit.H >= height {
		y = min(y, r.Y+fit.Y+fit.H-height)
	}
	ui.Overlay(c, func() {
		input := ui.TextArea(c.Key("capture-caption"), &e.text).Absolute().Left(x).Top(y).MinHeight(0).Size(width, height).Padding(5, 7).Radius(4).Border(1, p.Theme.Accent).FontSize(size).Label("标注文字").Placeholder("输入文字").MaxLength(2000).AutoFocus()
		if col, err := parseColor(a.color); err == nil {
			input.TextColor(ui.RGB(col.R, col.G, col.B))
			if int(col.R)*299+int(col.G)*587+int(col.B)*114 > 160000 {
				input.Background(ui.Hex("#1C1C1E"))
			} else {
				input.Background(ui.Hex("#FFFFFF"))
			}
		}
		input.OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEnter || k.Mods != 0 {
				return false
			}
			e.text = k.Text()
			s.commitCaption()
			return true
		})
	})
}

func (s *Shell) captureEditButtons(c *ui.Context) {
	a := &s.capture
	if a.edit != nil {
		ui.Button(c, "取消输入").Height(28).OnClick(func() { a.resetCaptureInput(); a.canvas.Focus(c) })
		ui.PrimaryButton(c, "确定文字").Height(28).OnClick(func() { s.commitCaption() })
		return
	}
	if a.tool == capture.Text || a.tool == capture.Number {
		ui.Text(c, "点击文字或序号可编辑").FontSize(12).TextColor(c.Theme().TextMuted)
	}
	ui.Button(c, "删除标注").Height(28).Disabled(a.moveIndex < 0 || a.busy).OnClick(s.deleteSelectedMark)
}

func (a *captureState) captureHint() string {
	if a.doc == nil || a.busy {
		return a.status
	}
	if a.edit != nil {
		if a.edit.err != "" {
			return a.edit.err
		}
		return "Enter 确定文字 · Shift+Enter 换行 · Esc 取消输入"
	}
	if a.status != "" {
		return a.status
	}
	switch a.tool {
	case capture.Ellipse:
		return "单击放置椭圆，拖动画框 · Shift 画正圆 · 拖动内部移动，边角缩放"
	case capture.Text:
		return "点击图片输入文字 · 点击已有文字修改 · 拖动文字移动"
	case capture.Move:
		return "拖动标注移动 · 点击文字或序号编辑 · Delete 删除"
	}
	b := a.doc.Bounds()
	return fmt.Sprintf("%d × %d 像素 · %d 项标注", b.Dx(), b.Dy(), a.doc.MarkCount())
}
