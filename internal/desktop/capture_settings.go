package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/settings"
)

func (s *Shell) captureSettings(c *ui.Context, p Palette) {
	a := &s.capture
	ui.Row(c).Children(func() {
		header(c, "截图设置", "配置截图快捷键、编辑工具与本地服务。")
		ui.Spacer(c)
		ui.Button(c, "返回截图").OnClick(func() { s.page = "capture" })
	})
	ui.Segmented(c, &a.settingsTab, "常规", "工具显示", "编辑快捷键", "OCR 与图床")
	ui.Scroll(c).Grow(1).MinHeight(0).Gap(16).Children(func() {
		panel(c.Key(a.settingsTab), p).Children(func() {
			switch a.settingsTab {
			case 0:
				ui.Text(c, "全局截图快捷键").Bold()
				ui.TextInput(c, &a.draft.GlobalShortcut).Label("全局截图快捷键").Placeholder("CmdOrCtrl+Shift+A，留空可禁用")
				ui.Text(c, "文件名模板").Bold()
				ui.TextInput(c, &a.draft.Filename).Label("文件名模板")
				ui.Text(c, "变量：{Y} {M} {D} {H} {m} {s} {ms} {rand} {since_second} {since_millisecond}").FontSize(12).TextColor(p.Theme.TextMuted)
				ui.Checkbox(c, &a.draft.AutoCenter, "贴图窗口自动居中")
				ui.Checkbox(c, &a.draft.Border, "贴图显示边框")
				ui.Button(c, "恢复原图范围").Disabled(a.doc == nil || a.busy).OnClick(func() { a.doc.ResetCrop(); s.requestCaptureRender() })
			case 1:
				ui.Text(c, "在编辑工具栏显示").Bold()
				for _, tool := range annotationTools {
					enabled := !strings.Contains(","+a.draft.HiddenTools+",", ","+string(tool.kind)+",")
					ui.Checkbox(c.Key(tool.kind), &enabled, tool.name).OnClick(func() {
						parts := strings.FieldsFunc(a.draft.HiddenTools, func(r rune) bool { return r == ',' })
						parts = slices.DeleteFunc(parts, func(v string) bool { return v == string(tool.kind) })
						if !enabled {
							parts = append(parts, string(tool.kind))
						}
						a.draft.HiddenTools = strings.Join(parts, ",")
					})
				}
			case 2:
				ui.Text(c, "支持 | 分隔多个快捷键；输入框内 Alt+R 开始录制，Esc 取消录制。").FontSize(12).TextColor(p.Theme.TextMuted)
				for _, item := range bindingLabels {
					value := a.bindingInputs[item.id]
					ui.Row(c.Key(item.id)).Gap(12).Children(func() {
						ui.Text(c, item.label).Width(120)
						ui.TextInput(c, value).Label("快捷键 " + item.label).Grow(1).OnChange(func() { a.bindings[item.id] = *value }).HandleInput(func(ev ui.InputEvent) bool {
							if ev.Kind != ui.InputKeyDown {
								return false
							}
							if ev.Mods == ui.Alt && ev.Key == ui.KeyR {
								a.recording = item.id
								a.status = "请按下新的快捷键…"
								return true
							}
							if a.recording != item.id {
								return false
							}
							if ev.Key == ui.KeyEscape {
								a.recording = ""
								return true
							}
							chord := formatShortcut(ev.Mods, ev.Key)
							if chord == "" {
								return true
							}
							*value = chord
							a.bindings[item.id] = chord
							a.recording = ""
							a.status = "快捷键已录制，保存后生效"
							return true
						})
					})
				}
			case 3:
				ui.Text(c, "本地 OCR（Tesseract）").Bold()
				ui.TextInput(c, &a.draft.OCRExecutable).Label("OCR 程序路径").Placeholder("留空则从 PATH 查找 tesseract")
				ui.TextInput(c, &a.draft.OCRLanguage).Label("OCR 语言").Placeholder("eng 或 chi_sim+eng，需要安装对应语言包")
				ui.Divider(c)
				ui.Text(c, "本地图床服务").Bold()
				ui.Text(c, "仅点击上传时发送当前图片到 127.0.0.1 的指定端口，兼容原项目图床协议。").FontSize(12).TextColor(p.Theme.TextMuted)
				ui.TextInput(c, &a.port).Label("图床端口").Placeholder("4126")
				ui.TextInput(c, &a.draft.UploadBed).Label("图床名称").Placeholder("图床名称，可留空")
				ui.Checkbox(c, &a.draft.UploadClose, "上传成功后关闭图片")
			}
		})
	})
	ui.Row(c).Gap(8).Children(func() {
		ui.PrimaryButton(c, "保存截图设置").OnClick(s.saveCaptureSettings)
		ui.Button(c, "恢复截图默认设置").OnClick(func() {
			a.draft = settings.DefaultCapture()
			a.port = strconv.Itoa(a.draft.UploadPort)
			a.bindings = defaultBindings()
			a.resetBindingInputs()
		})
		ui.Spacer(c)
		ui.Text(c, a.status).FontSize(12).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…")
	})
}

var bindingLabels = []struct{ id, label string }{
	{"move", "移动"}, {"rectangle", "矩形"}, {"ellipse", "椭圆"}, {"line", "直线"}, {"arrow", "箭头"}, {"brush", "画笔"}, {"text", "文字"}, {"number", "序号"}, {"eraser", "橡皮"}, {"mosaic", "马赛克"}, {"crop", "裁剪"}, {"copy", "复制图片"}, {"save", "保存图片"}, {"saveClose", "保存并关闭"}, {"copyClose", "复制并关闭"}, {"undo", "撤销"}, {"redo", "重做"}, {"pin", "置顶贴图"}, {"ocr", "OCR"}, {"upload", "上传图床"}, {"clear", "清除墨迹"}, {"clearAll", "清除全部标注"}, {"randomColor", "切换颜色"}, {"toolbar", "显示/隐藏工具栏"}, {"close", "关闭图片"},
}

func (s *Shell) saveCaptureSettings() {
	a := &s.capture
	port, err := strconv.Atoi(a.port)
	if err != nil {
		a.status = "图床端口应为数字"
		return
	}
	a.draft.UploadPort = port
	seen := map[string]string{}
	for _, item := range bindingLabels {
		for _, chord := range strings.Split(a.bindings[item.id], "|") {
			if strings.TrimSpace(chord) == "" {
				continue
			}
			mods, key, ok := parseShortcut(chord)
			if !ok {
				a.status = "无效快捷键：" + item.label
				return
			}
			canonical := fmt.Sprintf("%d/%d", mods, key)
			if prior, ok := seen[canonical]; ok && prior != item.id {
				a.status = "快捷键冲突：" + item.label
				return
			}
			seen[canonical] = item.id
		}
	}
	data, _ := json.Marshal(a.bindings)
	a.draft.Bindings = string(data)
	if err := a.draft.Validate(); err != nil {
		a.status = err.Error()
		return
	}
	if _, err := capture.Filename(a.draft.Filename, time.Now()); err != nil {
		a.status = err.Error()
		return
	}
	if s.d.Capture != nil && s.d.Capture.SetHotkey != nil {
		if err := s.d.Capture.SetHotkey(a.draft.GlobalShortcut); err != nil {
			a.status = "快捷键注册失败，可能已被其他程序占用"
			return
		}
	}
	s.prefs.Capture = a.draft
	a.status = "正在保存…"
	s.d.SavePreferences(s.prefs, func(err error) {
		if s.closed {
			return
		}
		if err != nil {
			a.status = "保存失败，设置仅在当前会话生效"
		} else {
			a.status = "截图设置已保存"
		}
	})
}

func formatShortcut(mods ui.Modifiers, key ui.Key) string {
	name := ""
	switch {
	case key >= ui.KeyA && key <= ui.KeyZ:
		name = string(rune('A' + key - ui.KeyA))
	case key >= ui.Key0 && key <= ui.Key9:
		name = string(rune('0' + key - ui.Key0))
	default:
		for n, k := range map[string]ui.Key{"Enter": ui.KeyEnter, "Tab": ui.KeyTab, "Space": ui.KeySpace, "Delete": ui.KeyDelete, "=": ui.KeyEqual, "-": ui.KeyMinus} {
			if key == k {
				name = n
				break
			}
		}
	}
	if name == "" {
		return ""
	}
	var parts []string
	if mods&ui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&ui.Super != 0 {
		parts = append(parts, "Super")
	}
	if mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	return strings.Join(append(parts, name), "+")
}
