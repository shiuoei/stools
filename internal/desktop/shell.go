// Package desktop owns presentation and UI state. All mutations run on the UI thread.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/settings"
	"github.com/shiuoei/stools/internal/task"
	"github.com/shiuoei/stools/internal/tool"
	"github.com/shiuoei/stools/internal/tool/jsonfmt"
)

type Dependencies struct {
	Registry    *tool.Registry
	Catalog     []tool.Entry
	Runner      *task.Runner
	Logger      *slog.Logger
	Preferences settings.Preferences
	// Dispatch enqueues a function on the main thread (Window.Update).
	Dispatch        func(func())
	SavePreferences func(settings.Preferences, func(error))
	OpenPath        func(string) error
	DataDir         string
	LogDir          string
	Version         string
	StartupNotice   string
	Capture         *CaptureActions
	Cutout          *CutoutActions
	Directory       *DirectoryActions
	Ports           *PortActions
	Customs         *CustomsActions
	Recorder        *RecorderActions
	Startup         *StartupActions
	Updates         *UpdateActions
	Window          *WindowActions
	FilesSettled    func()
}

type Shell struct {
	d                Dependencies
	prefs            settings.Preferences
	page             string
	query            string
	selected         string
	input            string
	output           string
	status           string
	failed           bool
	busy             bool
	closed           bool
	job              uint64
	jsonIndent       string
	jsonSort         bool
	jsonOperation    jsonfmt.Operation
	settingsStatus   string
	dark             bool
	capture          captureState
	cutout           cutoutState
	cutoutWorkers    sync.WaitGroup
	captureClosed    func()
	collection       string
	launchCounts     map[string]int
	searchHandle     ui.Handle
	catalogGrid      ui.GridState
	sortMode         string
	launcherStatus   string
	favoriteSave     uint64
	group            directoryState
	directoryWorkers sync.WaitGroup
	ports            portState
	portWorkers      sync.WaitGroup
	portActive       atomic.Bool
	customs          customsState
	customsWorkers   sync.WaitGroup
	customsActive    atomic.Bool
	recording        recorderState
	recordWorkers    sync.WaitGroup
	startup          startupState
	updateStatus     string
	windowSave       uint64
	windowNotice     string
}

func New(d Dependencies) *Shell {
	d.Preferences = d.Preferences.Clone()
	d.Preferences.Favorites = tool.CanonicalIDs(d.Preferences.Favorites)
	customState := newCustomsState()
	if d.Customs != nil {
		customState.directory = d.Customs.Downloads
	}
	return &Shell{d: d, prefs: d.Preferences.Clone(), page: "tools", collection: "all", launchCounts: make(map[string]int), status: "就绪", settingsStatus: d.StartupNotice, windowNotice: d.StartupNotice, capture: newCaptureState(d.Preferences.Capture), group: newDirectoryState(), ports: newPortState(d.Preferences.Ports), customs: customState, recording: newRecorderState()}
}

func (s *Shell) Close() {
	s.leaveCutout()
	if s.startup.cancel != nil {
		s.startup.cancel()
	}
	s.startup.job++
	s.stopRecordingAudioTest()
	if s.recording.cancel != nil {
		s.recording.cancel()
	}
	s.recording.job++
	s.recording.listJob++
	s.closeRecordingPreview()
	if s.customs.cancel != nil {
		s.customs.cancel()
	}
	s.customs.job++
	s.leavePorts()
	s.closed = true
	s.job++
	if s.group.cancel != nil {
		s.group.cancel()
	}
	s.group.job++
	if s.capture.cancel != nil {
		s.capture.cancel()
	}
	if s.capture.renderCancel != nil {
		s.capture.renderCancel()
	}
	s.capture.resetCaptureInput()
	if s.capture.ocrCheck != nil {
		s.capture.ocrCheck()
	}
	s.d.Runner.Close()
}

func (s *Shell) View(c *ui.Context) {
	dark := c.Theme().Dark
	// MyGo resets the frame's default theme from the system before each build.
	if s.prefs.Theme == "light" {
		dark = false
	}
	if s.prefs.Theme == "dark" {
		dark = true
	}
	s.dark = dark
	p := palette(dark)
	preferences := c.Preferences()
	preferences.Accent = p.Theme.Accent
	theme := p.Theme.WithPreferences(preferences)
	p.Theme = *theme
	c.SetTheme(theme)
	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		s.sidebar(c, p)
		ui.Column(c).Grow(1).MinWidth(0).Padding(24).Gap(16).Children(func() {
			ui.Row(c).Height(28).Gap(12).Children(func() {
				if s.windowNotice == "" {
					ui.Text(c, s.breadcrumb()).FontSize(12).TextColor(theme.TextMuted).Grow(1)
				} else {
					ui.Text(c, s.windowNotice).Role(ui.RoleStatus).FontSize(12).TextColor(theme.TextMuted).Grow(1).MinWidth(0).SingleLine().Tooltip(s.windowNotice)
					ui.Button(c, "关闭提示").Height(26).OnClick(func() { s.windowNotice = "" })
				}
				if ui.ButtonBase(c).Label("切换深浅色").Tooltip("切换深浅色").Size(28, 28).Radius(8).Children(func() { ui.Icon(c, themeIcon).Size(17, 17) }).Clicked() {
					next := "dark"
					if dark {
						next = "light"
					}
					s.setTheme(next)
				}
			})
			ui.Column(c.Key(s.page)).Grow(1).MinHeight(0).Gap(20).Children(func() {
				switch s.page {
				case "tools":
					s.tools(c, p)
				case "workspace":
					s.workspace(c, p)
				case "settings":
					s.settings(c, p)
				case "about":
					s.about(c, p)
				case "capture":
					s.capturePage(c, p)
				case "cutout":
					s.cutoutPage(c, p)
				case "capture-settings":
					s.captureSettings(c, p)
				case "directory":
					s.directoryPage(c, p)
				case "ports":
					s.portPage(c, p)
				case "customs":
					s.customsPage(c, p)
				case "recorder":
					s.recorderPage(c, p)
				}
			})
			ui.Row(c).Gap(12).Children(func() {
				ui.Text(c, "STools  ·  顺手的工具，就在这里").FontSize(11).TextColor(theme.TextMuted).Grow(1)
				if s.recording.running {
					ui.Button(c, "返回正在录制").OnClick(func() { s.leaveCutout(); s.page = "recorder" })
				} else if s.launcherStatus != "" {
					ui.Text(c, s.launcherStatus).Role(ui.RoleStatus).FontSize(11).TextColor(theme.TextMuted).SingleLine()
				} else {
					ui.Text(c, "Ctrl / Cmd + K  搜索工具").FontSize(11).TextColor(theme.TextMuted)
				}
			})
		})
	})
	c.OnWindowShortcut(ui.Cmd, ui.KeyK, func() { s.showCollection("all"); s.searchHandle.Focus(); s.searchHandle.SelectAll() })
}

func (s *Shell) sidebar(c *ui.Context, p Palette) {
	ui.Column(c).Width(224).Shrink(0).Padding(20, 16).Gap(6).Background(p.Sidebar).
		BorderWidth(0, 1, 0, 0).BorderColor(p.Theme.Border).Children(func() {
		ui.Row(c).Padding(8, 4, 28, 4).Gap(12).Children(func() {
			ui.Box(c).Size(36, 36).Radius(12).Background(p.Selected).Center().Children(func() {
				ui.Text(c, "S").FontSize(20).Bold().TextColor(p.Theme.Accent)
			})
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, "STools").FontSize(17).Bold()
				ui.Text(c, "让日常工作更简单").FontSize(11).TextColor(p.Theme.TextMuted)
			})
		})
		ui.Text(c, "我的空间").Padding(8).FontSize(11).TextColor(p.Theme.TextMuted)
		s.collectionNav(c, p, "all", "全部工具", toolsIcon, len(s.d.Catalog))
		s.collectionNav(c, p, "favorites", "我喜欢的", starIcon, len(tool.FilterCatalog(s.d.Catalog, tool.CatalogFilter{FavoritesOnly: true, Favorites: s.prefs.Favorites})))
		ui.Text(c, "工具分类").Padding(16, 8, 8, 8).FontSize(11).TextColor(p.Theme.TextMuted)
		ui.Scroll(c).Grow(1).MinHeight(0).Gap(6).Children(func() {
			for _, category := range s.categories() {
				glyph := dataIcon
				if category == "图像与屏幕" {
					glyph = captureIcon
				} else if category == "文件与目录" {
					glyph = folderIcon
				} else if category == "网络与连接" {
					glyph = networkIcon
				} else if category == "文档与办公" {
					glyph = documentIcon
				}
				s.collectionNav(c, p, category, category, glyph, len(tool.FilterCatalog(s.d.Catalog, tool.CatalogFilter{Category: category})))
			}
		})
		ui.Divider(c)
		s.nav(c, p, "settings", "设置", settingsIcon, s.page == "settings")
		s.nav(c, p, "about", "关于", infoIcon, s.page == "about")
		ui.Text(c, s.d.Version).Padding(12, 8).FontSize(11).TextColor(p.Theme.TextMuted)
	})
}

func (s *Shell) nav(c *ui.Context, p Palette, page, label string, glyph *ui.SVG, active bool) {
	b := ui.ButtonBase(c.Key(page)).Height(40).Radius(8).Padding(10).Gap(10).Justify(ui.Start).Label(label)
	if active {
		b.Background(p.Selected).TextColor(p.Theme.Accent)
	} else if b.Hovered() {
		b.Background(p.Muted)
	}
	b.Children(func() { ui.Icon(c, glyph).Size(18, 18); ui.Text(c, label) })
	b.OnClick(func() {
		s.leaveCutout()
		s.closeRecordingPreview()
		s.PauseCustoms()
		if s.page == "ports" {
			s.leavePorts()
		}
		s.page = page
		if page == "settings" {
			s.RefreshStartup()
		}
	})
}

func header(c *ui.Context, title, subtitle string) {
	ui.Column(c).Gap(6).Children(func() {
		ui.Text(c, title).FontSize(22).Bold()
		ui.Text(c, subtitle).FontSize(13).TextColor(c.Theme().TextMuted)
	})
}

func panel(c *ui.Context, p Palette) ui.Element {
	return ui.Column(c).Padding(20).Gap(16).Radius(12).Background(p.Theme.Surface).Border(1, p.Theme.Border)
}

func (s *Shell) workspace(c *ui.Context, p Palette) {
	t, ok := s.d.Registry.Get(s.selected)
	if !ok {
		header(c, "工具不可用", "请返回工具箱重新选择。")
		return
	}
	header(c, t.Info().Name, t.Info().Description)
	isJSON := s.selected == "json.format"
	runTitle := "运行工具"
	if isJSON {
		runTitle = "格式化"
	}
	ui.Row(c).Gap(8).Children(func() {
		ui.PrimaryButton(c, runTitle).Label("运行工具").Tooltip("Ctrl / Cmd + Enter").Disabled(s.busy || s.input == "").OnClick(func() { s.jsonOperation = jsonfmt.Format; s.run() })
		if isJSON {
			for _, action := range []struct {
				label string
				op    jsonfmt.Operation
			}{{"压缩", jsonfmt.Compact}, {"校验", jsonfmt.Validate}, {"转义", jsonfmt.Escape}, {"反转义", jsonfmt.Unescape}} {
				ui.Button(c.Key(action.label), action.label).Disabled(s.busy || s.input == "").OnClick(func() { s.jsonOperation = action.op; s.run() })
			}
		}
		ui.Button(c, "取消任务").Disabled(!s.busy).OnClick(func() { s.d.Runner.Cancel(); s.status = "正在取消…" })
		ui.Button(c, "清空内容").Disabled(s.busy).OnClick(func() { s.input, s.output, s.status = "", "", "就绪"; s.failed = false })
		ui.Spacer(c)
		ui.Button(c, "返回工具箱").OnClick(func() { s.page = "tools" })
	})
	if isJSON {
		ui.Row(c).Gap(12).Children(func() {
			if s.jsonIndent == "" {
				s.jsonIndent = "2 空格"
			}
			ui.Text(c, "缩进").TextColor(p.Theme.TextMuted)
			ui.Select(c, &s.jsonIndent, []string{"2 空格", "4 空格", "Tab"}).Label("JSON 缩进").Width(112).Disabled(s.busy)
			ui.Checkbox(c, &s.jsonSort, "按键名排序").Disabled(s.busy)
			ui.Spacer(c)
			ui.Text(c, "默认保留字段顺序 · 转义 / 反转义仅处理一层").FontSize(11).TextColor(p.Theme.TextMuted)
		})
	}
	ui.Row(c).Grow(1).MinHeight(0).Gap(16).AlignItems(ui.Stretch).Children(func() {
		panel(c.Key("input-panel"), p).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, "输入").Bold().Grow(1)
				services := c.Services()
				ui.Button(c, "粘贴").Disabled(s.busy).OnClick(func() {
					value := services.ReadClipboard()
					if value == "" {
						s.status, s.failed = "剪贴板中没有文本", false
						return
					}
					if len(value) > tool.MaxInputBytes {
						s.status, s.failed = "输入不能超过 1 MiB", true
						return
					}
					s.input = value
					s.inputChanged()
				})
				if isJSON {
					ui.Button(c, "示例").Disabled(s.busy || s.input != "").OnClick(func() {
						s.input = "{\"name\":\"STools\",\"enabled\":true,\"items\":[1,2,3],\"id\":9007199254740993}"
						s.inputChanged()
					})
				}
			})
			ui.TextArea(c, &s.input).Label("工具输入").Placeholder("在这里粘贴 JSON…").Grow(1).MinHeight(0).Disabled(s.busy).
				OnChange(s.inputChanged)
			ui.Row(c).Height(32).Shrink(0).Children(func() {
				ui.Text(c, fmt.Sprintf("%s · 最多 1 MiB", textSize(s.input))).FontSize(11).TextColor(p.Theme.TextMuted)
			})
		})
		panel(c.Key("output-panel"), p).Grow(1).Basis(0).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, "结果").Bold().Grow(1)
				ui.Button(c, "用作输入").Disabled(s.busy || s.output == "" || len(s.output) > tool.MaxInputBytes || s.jsonOperation == jsonfmt.Validate).OnClick(func() { s.input = s.output; s.inputChanged() })
			})
			ui.TextArea(c, &s.output).Label("工具结果").Placeholder("运行结果会显示在这里").Grow(1).MinHeight(0).ReadOnly(true)
			ui.Row(c).Height(32).Shrink(0).Gap(8).Children(func() {
				ui.Text(c, textSize(s.output)).FontSize(11).TextColor(p.Theme.TextMuted).Grow(1)
				if ui.Button(c, "复制结果").Disabled(s.output == "" || s.busy).Clicked() {
					c.WriteClipboardThen(s.output, func(err error) {
						if err != nil {
							s.status, s.failed = "复制失败，请重试", true
						} else {
							s.status, s.failed = "结果已复制", false
						}
					})
				}
			})
		})
	})
	color := p.Theme.TextMuted
	if s.failed {
		color = p.Theme.Danger
	}
	ui.Text(c, s.status).Label("任务状态").Role(ui.RoleStatus).TextColor(color).FontSize(13).SingleLine().Ellipsis("…").Tooltip(s.status)
	c.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
		if !s.busy && s.input != "" {
			s.jsonOperation = jsonfmt.Format
			s.run()
		}
	})
}

func textSize(text string) string {
	lines := 0
	if text != "" {
		lines = strings.Count(text, "\n") + 1
	}
	if len(text) < 1024 {
		return fmt.Sprintf("%d 行 · %d B", lines, len(text))
	}
	return fmt.Sprintf("%d 行 · %.1f KiB", lines, float64(len(text))/1024)
}

func (s *Shell) inputChanged() {
	s.output, s.status, s.failed = "", "输入已更改，请运行工具", false
}

func (s *Shell) run() {
	t, ok := s.d.Registry.Get(s.selected)
	if !ok || s.busy || s.closed {
		return
	}
	if s.selected == "json.format" {
		indent := "  "
		if s.jsonIndent == "4 空格" {
			indent = "    "
		} else if s.jsonIndent == "Tab" {
			indent = "\t"
		}
		t = jsonfmt.Tool{Options: jsonfmt.Options{Operation: s.jsonOperation, Indent: indent, SortKeys: s.jsonSort}}
	}
	ch, err := s.d.Runner.Start(context.Background(), t, s.input, 30*time.Second)
	if err != nil {
		s.status, s.failed = err.Error(), true
		return
	}
	s.busy, s.failed, s.output, s.status = true, false, "", "正在处理…"
	s.job++
	job, input, id, dispatch := s.job, s.input, s.selected, s.d.Dispatch
	go func() {
		result := <-ch
		s.d.Logger.Info("tool_finished", "tool", id, "duration_ms", result.Duration.Milliseconds(), "success", result.Err == nil)
		dispatch(func() {
			if s.closed || s.job != job {
				return
			}
			s.busy = false
			if s.input != input || s.selected != id {
				return
			}
			s.failed = result.Err != nil
			switch {
			case errors.Is(result.Err, context.Canceled):
				s.status = "任务已取消"
				s.failed = false
			case errors.Is(result.Err, context.DeadlineExceeded):
				s.status = "处理超时，请缩小输入后重试"
			case result.Err != nil:
				s.status = result.Err.Error()
			default:
				s.output = result.Output
				s.status = fmt.Sprintf("处理完成 · %s", result.Duration.Round(time.Microsecond))
			}
		})
	}()
}

func (s *Shell) setTheme(theme string) {
	s.prefs.Theme = theme
	if s.customs.session {
		s.updateCustomFloat()
	}
	s.settingsStatus = "正在保存…"
	s.d.SavePreferences(s.prefs, func(err error) {
		if s.closed || s.prefs.Theme != theme {
			return
		}
		if err != nil {
			s.settingsStatus = "设置保存失败，本次选择仅对当前会话生效"
		} else {
			s.settingsStatus = "外观设置已保存"
		}
	})
}

func (s *Shell) settings(c *ui.Context, p Palette) {
	header(c, "设置", "调整外观、启动方式与本地应用数据。")
	panel(c, p).Children(func() {
		ui.Text(c, "外观").FontSize(16).Bold()
		ui.Text(c, "选择适合当前工作环境的主题。").TextColor(p.Theme.TextMuted)
		ui.Row(c).Gap(8).Children(func() {
			for _, option := range []struct{ id, label string }{{"system", "跟随系统"}, {"light", "浅色"}, {"dark", "深色"}} {
				b := ui.Button(c.Key(option.id), option.label)
				if s.prefs.Theme == option.id {
					b.Background(p.Selected).TextColor(p.Theme.Accent)
				}
				b.OnClick(func() { s.setTheme(option.id) })
			}
		})
	})
	s.startupSettings(c, p)
	panel(c, p).Children(func() {
		ui.Text(c, "本地数据").FontSize(16).Bold()
		ui.Text(c, "自动保存偏好和运行日志。图片仅在主动保存或上传时导出。").TextColor(p.Theme.TextMuted)
		ui.Row(c).Gap(8).Children(func() {
			ui.Button(c, "打开数据目录").OnClick(func() { s.openPath(s.d.DataDir) })
			ui.Button(c, "打开日志目录").OnClick(func() { s.openPath(s.d.LogDir) })
		})
	})
	ui.Text(c, s.settingsStatus).Role(ui.RoleStatus).FontSize(13).TextColor(p.Theme.TextMuted)
}

func (s *Shell) openPath(path string) {
	if err := s.d.OpenPath(path); err != nil {
		s.settingsStatus = "打开目录失败，请检查目录权限"
	}
}

func (s *Shell) about(c *ui.Context, p Palette) {
	header(c, "关于 STools", "一个可持续扩展的本地桌面工具箱。")
	panel(c, p).Children(func() {
		ui.Text(c, "STools").FontSize(24).Bold()
		ui.Text(c, "版本  "+s.d.Version).TextColor(p.Theme.TextMuted)
		ui.Divider(c)
		ui.Text(c, "运行时  "+runtime.Version())
		ui.Text(c, "平台  "+runtime.GOOS+" / "+runtime.GOARCH)
		ui.Text(c, "界面  MyGo 原生 UI").TextColor(p.Theme.TextMuted)
	})
	s.updatePanel(c, p)
}
