package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/ocr"
	"github.com/shiuoei/stools/internal/settings"
	"github.com/shiuoei/stools/internal/tool"
)

type Recognizer func(context.Context, capture.Snapshot, settings.CapturePreferences, func([]ocr.Line, error))

// CaptureActions is the desktop adapter. Callbacks are delivered on the UI thread.
type CaptureActions struct {
	Recognize   Recognizer
	InspectOCR  func(context.Context, func(ocr.ComponentState))
	InstallOCR  func(context.Context, func(error))
	QuickSelect func(context.Context, time.Duration, settings.Preferences, func(error))
	Select      func(context.Context, time.Duration, func(*capture.Document, error))
	Import      func(context.Context, string, string, func(*capture.Document, error))
	Output      func(context.Context, capture.Snapshot, string, settings.CapturePreferences, func(string, error))
	SetHotkey   func(string) error
}

type captureState struct {
	reading        *ocrSelection
	doc            *capture.Document
	bitmap         *ui.Bitmap
	renderedBounds image.Rectangle
	canvas         ui.Handle
	tool           capture.Kind
	color          string
	width          int
	fontSize       int
	edit           *captionEdit
	drag           *markDrag
	lift           *markPreview
	cursor         ui.Cursor
	dataURL        string
	status         string
	result         string
	busy           bool
	rendering      bool
	operation      uint64
	document       uint64
	cancel         context.CancelFunc
	gesture        *capture.Mark
	moveIndex      int
	hideToolbar    bool
	settingsTab    int
	ocrState       ocr.ComponentState
	ocrInstalling  bool
	ocrCheck       context.CancelFunc
	draft          settings.CapturePreferences
	bindings       map[string]string
	recording      string
	bindingInputs  map[string]*string
	port           string
	renderCancel   context.CancelFunc
}

func newCaptureState(p settings.CapturePreferences) captureState {
	a := captureState{tool: capture.Rectangle, color: "#FF3B30", width: 3, fontSize: 24, status: "就绪", draft: p, bindings: bindingsFor(p), moveIndex: -1, port: strconv.Itoa(p.UploadPort)}
	a.resetBindingInputs()
	return a
}

func (a *captureState) resetBindingInputs() {
	a.bindingInputs = make(map[string]*string)
	for k, v := range a.bindings {
		a.bindingInputs[k] = new(v)
	}
}
func (s *Shell) SetCaptureStatus(status string) { s.capture.status = status }

var annotationTools = []struct {
	kind capture.Kind
	name string
}{
	{capture.Move, "移动"}, {capture.Crop, "裁剪"}, {capture.Rectangle, "矩形"}, {capture.Ellipse, "椭圆"}, {capture.Line, "直线"}, {capture.Arrow, "箭头"}, {capture.Brush, "画笔"}, {capture.Text, "文字"}, {capture.Number, "序号"}, {capture.Eraser, "橡皮"}, {capture.Mosaic, "马赛克"},
}

func (s *Shell) capturePage(c *ui.Context, p Palette) {
	a := &s.capture
	header(c, "截图与标注", "截取屏幕、导入图片，在原图上完成标注与导出。")
	ui.Row(c).Gap(8).Children(func() {
		ui.PrimaryButton(c, "区域截图").Disabled(a.busy || s.d.Capture == nil).OnClick(func() { s.StartCapture(0, "edit") })
		ui.Button(c, "延时 3 秒").Disabled(a.busy || s.d.Capture == nil).OnClick(func() { s.StartCapture(3*time.Second, "edit") })
		ui.Button(c, "截图并复制").Disabled(a.busy || s.d.Capture == nil).OnClick(func() { s.StartCapture(0, "copyClose") })
		ui.Button(c, "截图并保存").Disabled(a.busy || s.d.Capture == nil).OnClick(func() { s.StartCapture(0, "saveClose") })
		ui.Spacer(c)
		ui.Button(c, "取消操作").Disabled(!a.busy).OnClick(s.cancelCapture)
		ui.Button(c, "截图设置").OnClick(func() {
			a.draft = s.prefs.Capture
			a.port = strconv.Itoa(a.draft.UploadPort)
			a.bindings = bindingsFor(a.draft)
			a.resetBindingInputs()
			s.page = "capture-settings"
			if a.settingsTab == 3 {
				s.inspectOCR()
			}
		})
	})
	if a.doc == nil {
		panel(c, p).Grow(1).Center().Children(func() {
			ui.Text(c, "捕捉此刻，标记重点").FontSize(22).Bold()
			ui.Text(c, "拖拽选择屏幕区域，或导入一张已有图片。").TextColor(p.Theme.TextMuted)
			ui.Text(c, "全局快捷键  "+s.prefs.Capture.GlobalShortcut).FontSize(12).TextColor(p.Theme.TextMuted)
			ui.Row(c).Gap(8).Children(func() {
				ui.Button(c, "导入图片").Disabled(a.busy || s.d.Capture == nil).OnClick(func() { s.importCapture("file", "") })
				ui.Button(c, "粘贴图片").Disabled(a.busy || s.d.Capture == nil).OnClick(func() { s.importCapture("clipboard", "") })
			})
			ui.Row(c).Width(520).Gap(8).Children(func() {
				ui.TextInput(c, &a.dataURL).Label("Base64 图片").Placeholder("data:image/png;base64,…").Grow(1)
				ui.Button(c, "导入 Base64").Disabled(a.busy || a.dataURL == "" || s.d.Capture == nil).OnClick(func() { s.importCapture("base64", a.dataURL) })
			})
		})
	} else {
		if !a.hideToolbar {
			s.captureToolbar(c, p)
		}
		s.captureCanvas(c, p)
		// Font metrics vary by platform; let export actions wrap before they
		// push the close button outside the minimum-width window.
		ui.Row(c).Gap(8).Wrap().Shrink(0).Children(func() {
			for _, action := range []struct{ id, label string }{{"copy", "复制图片"}, {"save", "保存图片"}, {"pin", "置顶贴图"}, {"ocr", "识别文字"}, {"upload", "上传图床"}, {"copyClose", "复制并关闭"}} {
				ui.Button(c.Key(action.id), action.label).Disabled(a.busy || a.rendering || s.d.Capture == nil).OnClick(func() { s.captureOutput(action.id) })
			}
			ui.PopoverMenuButton(c, "更多操作", func(m *ui.Menu) {
				if m.Item("清除墨迹").Chosen() {
					s.changeCaptureHistory("clear")
				}
				if m.Item("全部清屏").Chosen() {
					s.changeCaptureHistory("clearAll")
				}
				if m.Item("恢复原图范围").Chosen() {
					s.changeCaptureHistory("resetCrop")
				}
				m.Separator()
				if m.Item("保存并关闭").Disabled(s.d.Capture == nil).Chosen() {
					s.captureOutput("saveClose")
				}
				if m.Item("导入其他图片").Disabled(s.d.Capture == nil).Chosen() {
					s.importCapture("file", "")
				}
				if m.Item("显示/隐藏工具栏").Chosen() {
					a.hideToolbar = !a.hideToolbar
				}
			}).Disabled(a.busy || a.rendering)
			ui.Spacer(c)
			ui.Button(c, "关闭图片").Disabled(a.busy).OnClick(s.closeCaptureDocument)
		})
	}
	ui.Text(c, a.captureHint()).Key("capture-status").Role(ui.RoleStatus).FontSize(12).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…").Tooltip(a.captureHint())
	if a.result != "" {
		ui.Row(c).Gap(8).Height(64).Children(func() {
			ui.TextArea(c, &a.result).Label("识别或上传结果").ReadOnly(true).Grow(1).FillHeight()
			if a.reading != nil {
				ui.Button(c, "退出识别").OnClick(a.endReading)
			}
			if ui.Button(c, "复制文字结果").Clicked() {
				c.WriteClipboard(a.result)
			}
		})
	}
	s.captureShortcuts(c)
}

func (s *Shell) captureToolbar(c *ui.Context, p Palette) {
	a := &s.capture
	ui.Row(c).Gap(6).Wrap().Children(func() {
		for _, t := range annotationTools {
			if strings.Contains(","+s.prefs.Capture.HiddenTools+",", ","+string(t.kind)+",") {
				continue
			}
			b := ui.Button(c.Key(t.kind), t.name).Height(30).Disabled(a.busy || a.rendering)
			if a.reading == nil && a.tool == t.kind {
				b.Background(p.Selected).TextColor(p.Theme.Accent)
			}
			b.OnClick(func() { s.selectCaptureTool(t.kind) })
		}
		ui.Button(c, "撤销").Height(30).Disabled(a.busy || a.edit != nil || !a.doc.CanUndo()).OnClick(func() { s.changeCaptureHistory("undo") })
		ui.Button(c, "重做").Height(30).Disabled(a.busy || a.edit != nil || !a.doc.CanRedo()).OnClick(func() { s.changeCaptureHistory("redo") })
	})
	ui.Row(c).Gap(8).Children(func() {
		ui.Text(c, "颜色").FontSize(12)
		ui.TextInput(c, &a.color).OnChange(s.applyMarkStyle).Label("标注颜色").Width(92).Height(30)
		ui.Text(c, "线宽").FontSize(12)
		ui.Button(c, "−").Label("减小线宽").Height(30).OnClick(func() { a.width = max(1, a.width-1); s.applyMarkStyle() })
		ui.Textf(c, "%d px", a.width).FontSize(12)
		ui.Button(c, "+").Label("增大线宽").Height(30).OnClick(func() { a.width = min(128, a.width+1); s.applyMarkStyle() })
		ui.Text(c, "字号").FontSize(12)
		ui.Button(c, "A−").KeepFocus().Height(30).OnClick(func() { a.fontSize = max(8, a.fontSize-2); s.applyMarkStyle() })
		ui.Textf(c, "%d", a.fontSize).FontSize(12)
		ui.Button(c, "A+").KeepFocus().Height(30).OnClick(func() { a.fontSize = min(256, a.fontSize+2); s.applyMarkStyle() })
		ui.Spacer(c)
		s.captureEditButtons(c)
	})
}

// imageFit is shared by painting and input; coordinates stay exact across resize/DPI.
func imageFit(w, h float32, b image.Rectangle) ui.Rect {
	if w <= 0 || h <= 0 || b.Empty() {
		return ui.Rect{}
	}
	scale := min(w/float32(b.Dx()), h/float32(b.Dy()))
	width, height := float32(b.Dx())*scale, float32(b.Dy())*scale
	return ui.Rect{X: (w - width) / 2, Y: (h - height) / 2, W: width, H: height}
}

func (s *Shell) captureCanvas(c *ui.Context, p Palette) {
	s.captureCanvasSized(c, p, false)
}

func (s *Shell) captureCanvasSized(c *ui.Context, p Palette, quick bool) {
	a := &s.capture
	bitmap, bounds := a.bitmap, a.renderedBounds
	minimum, radius := float32(100), float32(12)
	if quick {
		minimum, radius = 0, 0
	}
	box := ui.Box(c.Key("capture-canvas")).Grow(1).MinHeight(minimum).Radius(radius).Background(p.Muted).Border(1, p.Theme.Border).Bind(&a.canvas).Focusable().Label("图片画布")
	if quick {
		box.AutoFocus()
	}
	box.Cursor(a.cursor).Draw(func(painter *ui.Painter, r ui.Rect) {
		if bitmap == nil {
			return
		}
		fit := imageFit(r.W, r.H, bounds)
		fit.X += r.X
		fit.Y += r.Y
		src := bitmap
		if a.lift != nil && a.lift.bitmap != nil {
			src = a.lift.bitmap
		}
		painter.Image(src, fit, ui.Contain)
		painter.Clip(fit, 0, func() {
			if a.reading != nil {
				a.reading.paint(painter, fit, bounds, p.Theme.Accent)
				return
			}
			if a.gesture != nil {
				drawGesture(painter, *a.gesture, fit, bounds)
			}
			if a.moveIndex >= 0 && a.doc != nil && a.edit == nil {
				m, ok := a.doc.MarkAt(a.moveIndex)
				if a.drag != nil && a.gesture != nil {
					m = *a.gesture
				}
				if ok {
					drawSelectionBox(painter, markBox(m, fit, bounds), p.Theme.Accent, resizable(m.Kind))
				}
			}
		})
	})
	box.HandleInput(func(ev ui.InputEvent) bool {
		r := a.canvas.Bounds(c)
		if a.reading != nil {
			return a.reading.pointer(ev, imageFit(r.W, r.H, bounds), bounds)
		}
		return s.capturePointer(ev, imageFit(r.W, r.H, bounds))
	})
	if a.edit != nil {
		s.captionInput(c, p)
	}
}

func (s *Shell) updateGesture(point capture.Point) {
	m := s.capture.gesture
	if m == nil {
		return
	}
	switch m.Kind {
	case capture.Brush, capture.Eraser, capture.Mosaic:
		last := m.Points[len(m.Points)-1]
		if len(m.Points) < capture.MaxPoints && math.Hypot(last.X-point.X, last.Y-point.Y) >= 1 {
			m.Points = append(m.Points, point)
		}
	case capture.Text, capture.Number:
	default:
		if len(m.Points) == 1 {
			m.Points = append(m.Points, point)
		} else {
			m.Points[1] = point
		}
	}
}

func parseColor(s string) (color.NRGBA, error) {
	if len(s) != 7 || s[0] != '#' {
		return color.NRGBA{}, fmt.Errorf("颜色应为 #RRGGBB")
	}
	n, err := strconv.ParseUint(s[1:], 16, 24)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("颜色应为 #RRGGBB")
	}
	return color.NRGBA{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n), A: 255}, nil
}

func drawGesture(p *ui.Painter, m capture.Mark, fit ui.Rect, b image.Rectangle) {
	if len(m.Points) == 0 {
		return
	}
	scale := fit.W / float32(b.Dx())
	point := func(q capture.Point) ui.Point {
		return ui.Point{X: fit.X + float32(q.X-float64(b.Min.X))*scale, Y: fit.Y + float32(q.Y-float64(b.Min.Y))*scale}
	}
	a, z := point(m.Points[0]), point(m.Points[len(m.Points)-1])
	col := ui.RGB(m.Color.R, m.Color.G, m.Color.B)
	path := &ui.Path{}
	if m.Kind == capture.Rectangle || m.Kind == capture.Crop {
		p.Stroke(ui.Rect{X: min(a.X, z.X), Y: min(a.Y, z.Y), W: float32(math.Abs(float64(z.X - a.X))), H: float32(math.Abs(float64(z.Y - a.Y)))}, col, 0, max(1, float32(m.Width)*scale))
		return
	}
	if m.Kind == capture.Ellipse {
		cx, cy := (a.X+z.X)/2, (a.Y+z.Y)/2
		rx, ry := max(a.X, z.X)-cx, max(a.Y, z.Y)-cy
		const k = 0.55228475 // cubic approximation of a quarter circle
		path.MoveTo(cx+rx, cy).
			CubeTo(cx+rx, cy+k*ry, cx+k*rx, cy+ry, cx, cy+ry).
			CubeTo(cx-k*rx, cy+ry, cx-rx, cy+k*ry, cx-rx, cy).
			CubeTo(cx-rx, cy-k*ry, cx-k*rx, cy-ry, cx, cy-ry).
			CubeTo(cx+k*rx, cy-ry, cx+rx, cy-k*ry, cx+rx, cy).Close()
		p.StrokePath(path, max(1, float32(m.Width)*scale), col)
		return
	}
	if m.Kind == capture.Text || m.Kind == capture.Number {
		size := float32(m.Size) * scale
		if m.Kind == capture.Number {
			p.FillPath(path.Circle(a.X, a.Y, max(10*scale, size*.65)), col)
			label := strconv.Itoa(m.Number)
			p.Text(a.X-size*float32(len(label))*.3, a.Y-size*.65, label, size, ui.Hex("#FFFFFF"))
			a.X += size
			a.Y -= size * .65
		}
		for _, line := range strings.Split(m.Text, "\n") {
			p.Text(a.X, a.Y, line, size, col)
			a.Y += size * 1.3
		}
		return
	}
	path.MoveTo(a.X, a.Y)
	for _, q := range m.Points[1:] {
		v := point(q)
		path.LineTo(v.X, v.Y)
	}
	if m.Kind == capture.Arrow {
		angle := math.Atan2(float64(z.Y-a.Y), float64(z.X-a.X))
		length := float32(max(12, m.Width*4)) * scale
		for _, offset := range []float64{-math.Pi / 6, math.Pi / 6} {
			path.MoveTo(z.X, z.Y).LineTo(z.X-length*float32(math.Cos(angle+offset)), z.Y-length*float32(math.Sin(angle+offset)))
		}
	}
	p.StrokePath(path, max(1, float32(m.Width)*scale), col)
}

func (s *Shell) setCaptureDocument(doc *capture.Document) {
	a := &s.capture
	if a.renderCancel != nil {
		a.renderCancel()
	}
	a.endReading()
	a.doc = doc
	a.document++
	a.bitmap = nil
	a.result = ""
	a.resetCaptureInput()
	a.moveIndex = -1
	a.rendering = false
	a.dataURL = ""
	s.leaveCutout()
	s.page = "capture"
	s.requestCaptureRender()
}

func (s *Shell) requestCaptureRender() {
	a := &s.capture
	if a.doc == nil || a.rendering || s.closed {
		return
	}
	a.rendering = true
	if !a.busy {
		a.status = ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.renderCancel = cancel
	snapshot, revision, generation, dispatch := a.doc.Snapshot(), a.doc.Revision(), a.document, s.d.Dispatch
	go func() {
		defer cancel()
		img, err := snapshot.Render(ctx)
		dispatch(func() {
			if s.closed || a.document != generation || a.doc == nil {
				return
			}
			a.rendering = false
			if a.doc.Revision() != revision {
				s.requestCaptureRender()
				return
			}
			if err != nil {
				a.status = "图片渲染失败"
				return
			}
			a.bitmap = ui.NewBitmap(img)
			a.renderedBounds = snapshot.Bounds()
		})
	}()
}

func (s *Shell) StartCapture(delay time.Duration, mode string) {
	if s.recording.running {
		s.launcherStatus = "请先停止录制，再使用截图选区"
		return
	}
	if s.closed || s.capture.busy || s.d.Capture == nil {
		return
	}
	a := &s.capture
	if s.launchCounts != nil {
		s.launchCounts[tool.CaptureToolID]++
	}
	ctx, id := s.beginCaptureOperation()
	a.status = "正在准备截图…"
	if mode == "edit" && s.d.Capture.QuickSelect != nil {
		s.launcherStatus = "正在截图…"
		s.d.Capture.QuickSelect(ctx, delay, s.prefs, func(err error) {
			if s.closed || a.operation != id {
				return
			}
			a.busy = false
			a.status = "截图快捷操作已结束"
			if err != nil {
				a.status = err.Error()
			}
			s.launcherStatus = a.status
		})
		return
	}
	s.leaveCutout()
	s.page = "capture"
	s.d.Capture.Select(ctx, delay, func(doc *capture.Document, err error) {
		if s.closed || a.operation != id {
			return
		}
		a.busy = false
		if err != nil {
			a.status = err.Error()
			return
		}
		if doc == nil {
			a.status = "截图已取消"
			return
		}
		s.setCaptureDocument(doc)
		if mode != "edit" {
			s.captureOutput(mode)
		}
	})
}

func (s *Shell) beginCaptureOperation() (context.Context, uint64) {
	a := &s.capture
	if a.cancel != nil {
		a.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.operation++
	a.busy = true
	return ctx, a.operation
}
func (s *Shell) cancelCapture() {
	a := &s.capture
	if a.cancel != nil {
		a.cancel()
	}
	a.operation++
	a.busy = false
	if a.ocrInstalling {
		a.ocrInstalling = false
		s.inspectOCR()
	}
	a.status = "操作已取消"
}

func (s *Shell) importCapture(source, payload string) {
	if s.capture.busy || s.d.Capture == nil {
		return
	}
	a := &s.capture
	ctx, id := s.beginCaptureOperation()
	a.status = "正在导入图片…"
	s.d.Capture.Import(ctx, source, payload, func(doc *capture.Document, err error) {
		if s.closed || a.operation != id {
			return
		}
		a.busy = false
		if err != nil {
			a.status = err.Error()
			return
		}
		if doc == nil {
			a.status = "导入已取消"
			return
		}
		s.setCaptureDocument(doc)
	})
}

func (s *Shell) captureOutput(action string) {
	a := &s.capture
	if a.busy || a.doc == nil || s.d.Capture == nil {
		return
	}
	if !s.commitCaption() {
		return
	}
	ctx, id := s.beginCaptureOperation()
	a.endReading()
	a.status = "正在处理…"
	if action == "ocr" {
		if s.d.Capture.Recognize == nil {
			a.busy = false
			a.status = "识别服务不可用"
			return
		}
		s.startReading(ctx, id)
		return
	}
	s.d.Capture.Output(ctx, a.doc.Snapshot(), action, s.prefs.Capture, func(result string, err error) {
		if s.closed || a.operation != id {
			return
		}
		a.busy = false
		if err != nil {
			a.status = err.Error()
			return
		}
		if action == "upload" {
			a.result = result
		}
		a.status = result

		if action == "upload" {
			a.status = "图床上传完成"
		}
		if action == "copyClose" || action == "saveClose" || (action == "upload" && s.prefs.Capture.UploadClose) {
			s.closeCaptureDocument()
		}
	})
}

func (s *Shell) closeCaptureDocument() {
	a := &s.capture
	if a.renderCancel != nil {
		a.renderCancel()
	}
	a.document++
	a.endReading()
	a.doc = nil
	a.bitmap = nil
	a.resetCaptureInput()
	a.result = ""
	a.moveIndex = -1
	a.rendering = false
	a.status = "图片已关闭"
	if s.captureClosed != nil {
		s.captureClosed()
	}
}

func defaultBindings() map[string]string {
	return map[string]string{
		"move": "1", "rectangle": "2", "ellipse": "3", "line": "4", "arrow": "5", "brush": "6", "text": "CmdOrCtrl+T", "number": "CmdOrCtrl+Y", "eraser": "8", "mosaic": "9", "crop": "0", "copy": "CmdOrCtrl+C", "save": "CmdOrCtrl+S", "saveClose": "CmdOrCtrl+Shift+S", "copyClose": "CmdOrCtrl+Shift+C|Enter", "undo": "CmdOrCtrl+Z", "redo": "CmdOrCtrl+Shift+Z", "pin": "Q", "ocr": "CmdOrCtrl+Q", "upload": "CmdOrCtrl+F", "clear": "CmdOrCtrl+P", "clearAll": "CmdOrCtrl+Shift+P", "randomColor": "CmdOrCtrl+R", "toolbar": "Tab", "close": "Escape",
	}
}
func bindingsFor(p settings.CapturePreferences) map[string]string {
	out := defaultBindings()
	var custom map[string]string
	_ = json.Unmarshal([]byte(p.Bindings), &custom)
	for k, v := range custom {
		if _, ok := out[k]; ok {
			out[k] = v
		}
	}
	return out
}

func parseShortcut(text string) (ui.Modifiers, ui.Key, bool) {
	var mods ui.Modifiers
	parts := strings.Split(strings.TrimSpace(text), "+")
	for _, part := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "ctrl", "control":
			mods |= ui.Ctrl
		case "cmdorctrl":
			mods |= ui.Cmd
		case "cmd", "super", "meta":
			mods |= ui.Super
		case "shift":
			mods |= ui.Shift
		case "alt", "option":
			mods |= ui.Alt
		default:
			return 0, 0, false
		}
	}
	name := strings.ToUpper(strings.TrimSpace(parts[len(parts)-1]))
	var key ui.Key
	if len(name) == 1 && name[0] >= 'A' && name[0] <= 'Z' {
		key = ui.KeyA + ui.Key(name[0]-'A')
	} else if len(name) == 1 && name[0] >= '0' && name[0] <= '9' {
		key = ui.Key0 + ui.Key(name[0]-'0')
	} else {
		keys := map[string]ui.Key{"ENTER": ui.KeyEnter, "ESC": ui.KeyEscape, "ESCAPE": ui.KeyEscape, "TAB": ui.KeyTab, "SPACE": ui.KeySpace, "DELETE": ui.KeyDelete, "=": ui.KeyEqual, "-": ui.KeyMinus}
		key = keys[name]
	}
	return mods, key, key != ui.KeyUnknown
}

func (s *Shell) captureShortcuts(c *ui.Context) {
	a := &s.capture
	if a.reading != nil {
		c.OnWindowShortcut(0, ui.KeyEscape, a.endReading)
		if !c.FocusTakesText() {
			c.OnWindowShortcut(ui.Cmd, ui.KeyA, func() { a.reading.all() })
			c.OnWindowShortcut(ui.Cmd, ui.KeyC, func() { c.WriteClipboard(a.result) })
		}
		return
	}
	if a.edit != nil || a.gesture != nil || a.drag != nil {
		c.OnWindowShortcut(0, ui.KeyEscape, func() { a.resetCaptureInput(); a.canvas.Focus(c) })
		return
	}
	if c.FocusTakesText() {
		return
	}
	if a.moveIndex >= 0 && !a.busy {
		c.OnShortcut(0, ui.KeyDelete, s.deleteSelectedMark)
	}
	for action, chords := range bindingsFor(s.prefs.Capture) {
		for _, chord := range strings.Split(chords, "|") {
			mods, key, ok := parseShortcut(chord)
			if !ok {
				continue
			}
			c.OnShortcut(mods, key, func() {
				if a.busy {
					return
				}
				for _, tool := range annotationTools {
					if action == string(tool.kind) {
						s.selectCaptureTool(tool.kind)
						return
					}
				}
				switch action {
				case "close":
					s.closeCaptureDocument()
				case "toolbar":
					a.hideToolbar = !a.hideToolbar
				case "randomColor":
					colors := []string{"#FF3B30", "#007AFF", "#34C759", "#FF9F0A", "#FFFFFF", "#1C1C1E"}
					for i, col := range colors {
						if a.color == col {
							a.color = colors[(i+1)%len(colors)]
							s.applyMarkStyle()
							return
						}
					}
					a.color = colors[0]
					s.applyMarkStyle()
				case "undo", "redo", "clear", "clearAll":
					s.changeCaptureHistory(action)
				default:
					s.captureOutput(action)
				}
			})
		}
	}
}
