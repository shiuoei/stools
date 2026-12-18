package desktop

import (
	"context"
	"image"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/settings"
)

// QuickCapture owns an independent editor for the transparent selection window.
// It shares the document/gesture/rendering implementation with the workspace,
// never its window handles or mutable session state. All methods are UI-thread only.
type QuickCapture struct {
	editor    *Shell
	selection image.Rectangle // display-local DIPs, not source image pixels
	options   bool
	finished  bool
	done      func()
}

func NewQuickCapture(doc *capture.Document, selection image.Rectangle, prefs settings.Preferences, dispatch func(func()), output func(context.Context, capture.Snapshot, string, settings.CapturePreferences, func(string, error)), done func()) *QuickCapture {
	s := &Shell{d: Dependencies{Dispatch: dispatch, Capture: &CaptureActions{}}, prefs: prefs, capture: newCaptureState(prefs.Capture)}
	q := &QuickCapture{editor: s, selection: selection, done: done}
	s.d.Capture.Output = func(ctx context.Context, snap capture.Snapshot, action string, p settings.CapturePreferences, complete func(string, error)) {
		output(ctx, snap, action, p, func(result string, err error) {
			complete(result, err)
			if action == "pin" && err == nil && !s.closed {
				q.finish()
			}
		})
	}
	s.captureClosed = q.finish
	s.setCaptureDocument(doc)
	return q
}

// Close releases a session without invoking its completion callback. Window
// teardown calls this even when a render or an output operation is in flight.
func (q *QuickCapture) Close() {
	s := q.editor
	if s.closed {
		return
	}
	s.closed = true
	s.captureClosed = nil
	s.capture.operation++
	if s.capture.cancel != nil {
		s.capture.cancel()
	}
	s.closeCaptureDocument()
}

func (q *QuickCapture) finish() {
	if q.finished {
		return
	}
	q.finished = true
	q.Close()
	q.done()
}

// quickToolbarRect keeps all actions on the selected display, including tiny
// regions and selections touching a screen edge. With no room outside the image,
// controls overlap the image; they are never part of the exported snapshot.
func quickToolbarRect(view image.Point, selection image.Rectangle, details int) (bar, panel image.Rectangle) {
	w := min(638, max(1, view.X-16))
	h := 40
	if w < 634 {
		h = 72
	}
	x := min(max(8, selection.Min.X), max(8, view.X-w-8))
	y := selection.Max.Y + 8
	above := false
	if y+h+details > view.Y-8 {
		if selection.Min.Y-8-h-details >= 8 {
			y = selection.Min.Y - 8 - h
			above = true
		} else {
			y = max(8, view.Y-8-h-details)
		}
	}
	bar = image.Rect(x, y, x+w, y+h)
	panel = image.Rect(x, y+h+4, x+w, y+h+details)
	if above {
		panel = image.Rect(x, y-details, x+w, y-4)
	}
	return
}

func quickBar(c *ui.Context, bar image.Rectangle, p Palette, children func()) {
	ui.Row(c.Key("quick-toolbar")).Absolute().Left(float32(bar.Min.X)).Top(float32(bar.Min.Y)).Size(float32(bar.Dx()), float32(bar.Dy())).Padding(6).Gap(2).Wrap().Radius(8).Background(p.Theme.Surface).Border(1, p.Theme.Border).Label("截图快捷工具栏").Children(children)
}

func quickTools(c *ui.Context, p Palette, hidden string, active capture.Kind, disabled bool, choose func(capture.Kind)) {
	for _, t := range annotationTools {
		if strings.Contains(","+hidden+",", ","+string(t.kind)+",") {
			continue
		}
		b := quickIconButton(c, t.name, quickIcons[string(t.kind)], p).Disabled(disabled).Selected(active == t.kind)
		if active == t.kind {
			b.Background(p.Selected).TextColor(p.Theme.Accent)
		}
		b.OnClick(func() { choose(t.kind) })
	}
}

// Activate carries the user's first tool or output through region acceptance.
func (q *QuickCapture) Activate(action string) {
	if action == "" {
		return
	}
	for _, t := range annotationTools {
		if string(t.kind) == action {
			q.editor.selectCaptureTool(t.kind)
			q.options = t.kind != capture.Move && t.kind != capture.Crop
			return
		}
	}
	q.editor.captureOutput(action)
}

func (q *QuickCapture) View(c *ui.Context) {
	s, a := q.editor, &q.editor.capture
	dark := c.Theme().Dark
	if s.prefs.Theme != "system" {
		dark = s.prefs.Theme == "dark"
	}
	p := palette(dark)
	p.Theme = *p.Theme.WithPreferences(c.Preferences())
	c.SetTheme(&p.Theme)
	c.Root().Background(ui.Transparent)
	if s.closed || a.doc == nil {
		return
	}
	w, h := c.Size()
	details := 28
	showOptions := q.options || a.tool == capture.Text || a.tool == capture.Number || a.moveIndex >= 0
	showOptions = showOptions && a.reading == nil
	if showOptions {
		details += 44
	}
	if a.result != "" {
		details += 104
	}
	bar, panel := quickToolbarRect(image.Pt(int(w), int(h)), q.selection, details)
	ui.Box(c).Fill().Children(func() {
		r := q.selection
		ui.Column(c.Key("quick-image")).Absolute().Left(float32(r.Min.X)).Top(float32(r.Min.Y)).Size(float32(r.Dx()), float32(r.Dy())).Border(1, p.Theme.Accent).Children(func() {
			s.captureCanvasSized(c, p, true)
		})
		if a.hideToolbar {
			return
		}
		quickBar(c, bar, p, func() {
			active := a.tool
			if a.reading != nil {
				active = ""
			}
			quickTools(c, p, s.prefs.Capture.HiddenTools, active, a.busy || a.rendering, func(k capture.Kind) {
				s.selectCaptureTool(k)
				q.options = k != capture.Move && k != capture.Crop
			})
			quickActions(c, p, q, s.captureOutput, q.finish)
		})
		ui.Column(c.Key("quick-options")).Absolute().Left(float32(panel.Min.X)).Top(float32(panel.Min.Y)).Size(float32(panel.Dx()), float32(panel.Dy())).Padding(4, 8).Gap(4).Radius(8).Background(p.Theme.Surface).Border(1, p.Theme.Border).Children(func() {
			if showOptions {
				q.properties(c, p)
			}
			ui.Text(c, a.captureHint()).Role(ui.RoleStatus).FontSize(12).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…").Tooltip(a.captureHint())
			if a.result != "" {
				ui.Row(c).Height(92).Gap(6).Children(func() {
					ui.TextArea(c, &a.result).ReadOnly(true).Label("识别或上传结果").Grow(1).FillHeight()
					if a.reading != nil {
						ui.Button(c, "退出识别").OnClick(a.endReading)
					}
					ui.Button(c, "复制结果").OnClick(func() { c.WriteClipboard(a.result) })
				})
			}
		})
	})
	// Window scope keeps cancellation available while a text field has focus,
	// and while a worker is busy. Closing also invalidates every pending callback.
	if a.reading == nil && a.edit == nil && a.drag == nil && a.gesture == nil {
		c.OnWindowShortcut(0, ui.KeyEscape, q.finish)
	}
	s.captureShortcuts(c)
}

// Keep output and completion buttons in the same positions before and after
// acceptance. History is only available once there is an editing session.
func quickActions(c *ui.Context, p Palette, q *QuickCapture, output func(string), cancel func()) {
	var a *captureState
	if q != nil {
		a = &q.editor.capture
	}
	disabled := a != nil && (a.busy || a.rendering)
	historyDisabled := a == nil || disabled || a.edit != nil
	quickDivider(c, p)
	quickIconButton(c, "撤销", quickIcons["undo"], p).Disabled(historyDisabled || !a.doc.CanUndo()).OnClick(func() { q.editor.changeCaptureHistory("undo") })
	quickIconButton(c, "重做", quickIcons["redo"], p).Disabled(historyDisabled || !a.doc.CanRedo()).OnClick(func() { q.editor.changeCaptureHistory("redo") })
	quickDivider(c, p)
	for _, action := range []struct{ id, label string }{{"pin", "置顶贴图"}, {"save", "保存图片"}, {"copy", "复制图片"}} {
		quickIconButton(c, action.label, quickIcons[action.id], p).Disabled(disabled).OnClick(func() { output(action.id) })
	}
	if a != nil && a.reading != nil {
		quickIconButton(c, "退出文字识别", quickIcons["ocr"], p).Selected(true).Background(p.Selected).TextColor(p.Theme.Accent).OnClick(a.endReading)
	} else {
		quickIconButton(c, "识别文字", quickIcons["ocr"], p).Disabled(disabled).OnClick(func() { output("ocr") })
	}
	quickIconButton(c, "更多操作", quickIcons["more"], p).Disabled(disabled).PopoverMenuButton(func(m *ui.Menu) {
		if q != nil && m.Item("标注选项").Chosen() {
			q.options = !q.options
		}

		if m.Item("上传图床").Chosen() {
			output("upload")
		}
		if m.Item("保存并关闭").Chosen() {
			output("saveClose")
		}
		if q != nil {
			m.Separator()
			if m.Item("清除墨迹").Disabled(a.edit != nil).Chosen() {
				q.editor.changeCaptureHistory("clear")
			}
			if m.Item("全部清屏").Disabled(a.edit != nil).Chosen() {
				q.editor.changeCaptureHistory("clearAll")
			}
		}
	})
	quickDivider(c, p)
	quickIconButton(c, "取消截图", quickIcons["close"], p).Tooltip("取消截图 · Esc").OnClick(cancel)
	quickIconButton(c, "完成截图", quickIcons["done"], p).Tooltip("复制并完成 · Enter").TextColor(p.Theme.Accent).Disabled(disabled).OnClick(func() { output("copyClose") })
}

func (q *QuickCapture) properties(c *ui.Context, p Palette) {
	a := &q.editor.capture
	ui.Row(c).Height(36).Gap(6).Children(func() {
		for _, col := range []string{"#FF3B30", "#007AFF", "#34C759", "#FF9F0A", "#FFFFFF", "#1C1C1E"} {
			b := ui.ButtonBase(c.Key(col)).KeepFocus().Size(18, 18).Radius(9).Background(ui.Hex(col)).Label("颜色 " + col).Tooltip(col).OnClick(func() { a.color = col; q.editor.applyMarkStyle() })
			if a.color == col {
				b.Border(2, p.Theme.Accent)
			} else {
				b.Border(1, p.Theme.Border)
			}
		}
		if a.textStyle() {
			ui.Button(c, "A−").KeepFocus().Label("减小字号").Padding(0, 4).Size(40, 28).OnClick(func() { a.fontSize = max(8, a.fontSize-2); q.editor.applyMarkStyle() })
			ui.Textf(c, "%d px", a.fontSize).Width(48).FontSize(12)
			ui.Button(c, "A+").KeepFocus().Label("增大字号").Padding(0, 4).Size(40, 28).OnClick(func() { a.fontSize = min(256, a.fontSize+2); q.editor.applyMarkStyle() })
		} else {
			ui.Button(c, "−").Label("减小线宽").Padding(0, 4).Size(30, 28).OnClick(func() { a.width = max(1, a.width-1); q.editor.applyMarkStyle() })
			ui.Textf(c, "%d px", a.width).FontSize(12).Width(48)
			ui.Button(c, "+").Label("增大线宽").Padding(0, 4).Size(30, 28).OnClick(func() { a.width = min(128, a.width+1); q.editor.applyMarkStyle() })
		}
		ui.Spacer(c)
		q.editor.captureEditButtons(c)
	})
}

func quickIconButton(c *ui.Context, label string, glyph *ui.SVG, p Palette) ui.Element {
	return ui.ButtonBase(c.Key(label)).Size(28, 28).Radius(5).Label(label).Tooltip(label).KeepFocus().TextColor(p.Theme.TextMuted).Children(func() { ui.Icon(c, glyph).Size(19, 19) })
}

func quickDivider(c *ui.Context, p Palette) {
	ui.Box(c).Width(6).Height(24).Draw(func(painter *ui.Painter, r ui.Rect) {
		painter.Fill(ui.Rect{X: r.X + 3, Y: r.Y + 3, W: 1, H: 18}, p.Theme.Border, 0)
	})
}

var quickIcons = map[string]*ui.SVG{
	"ocr":       icon(`<path d="M3 8V3h5M16 3h5v5M3 16v5h5M16 21h5v-5M7 8h10M12 8v9M9 17h6"/>`),
	"move":      icon(`<path d="M12 3v18M3 12h18M9 6l3-3 3 3M9 18l3 3 3-3M6 9l-3 3 3 3M18 9l3 3-3 3"/>`),
	"crop":      icon(`<path d="M6 3v15h15M3 6h15v15"/>`),
	"rectangle": icon(`<rect x="4" y="4" width="16" height="16" rx="2"/>`),
	"ellipse":   icon(`<circle cx="12" cy="12" r="8"/>`),
	"line":      icon(`<path d="M5 19L19 5"/>`),
	"arrow":     icon(`<path d="M5 19L19 5M9 5h10v10"/>`),
	"brush":     icon(`<path d="M14 5l5 5M5 15L17 3l4 4L9 19l-6 2z"/>`),
	"text":      icon(`<path d="M4 5h16M12 5v15M8 20h8M4 5v3M20 5v3"/>`),
	"number":    icon(`<circle cx="12" cy="12" r="9"/><path d="M10 9l2-2v10M10 17h4"/>`),
	"eraser":    icon(`<path d="M3 14l10-10a2 2 0 013 0l5 5-11 11H8zM8 9l7 7M10 20h11"/>`),
	"mosaic":    icon(`<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M9 3v18M15 3v18M3 9h18M3 15h18"/>`),
	"undo":      icon(`<path d="M3 5v6h6M3 11a8 8 0 111 7"/>`),
	"redo":      icon(`<path d="M21 5v6h-6M21 11a8 8 0 10-1 7"/>`),
	"pin":       icon(`<path d="M9 3h6M10 3v6l-4 5h12l-4-5V3M12 14v8"/>`),
	"save":      icon(`<path d="M4 3h13l4 4v14H3V3zM7 3v6h9V3M7 21v-8h10v8"/>`),
	"copy":      icon(`<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M16 8V3H3v13h5"/>`),
	"more":      icon(`<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>`),
	"close":     icon(`<path d="M5 5l14 14M19 5L5 19"/>`),
	"done":      icon(`<path d="M4 12l5 5L21 5"/>`),
}

func (q *QuickCapture) SetRecognizer(fn Recognizer) { q.editor.d.Capture.Recognize = fn }
