package desktop

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/browserassist"
	"github.com/shiuoei/stools/internal/tool"
	"github.com/shiuoei/stools/internal/tool/customs"
)

func (s *Shell) customsPage(c *ui.Context, p Palette) {
	a := &s.customs
	services := c.Services()
	ui.Column(c).Fill().Gap(12).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			header(c, "报关单下载", "导入编号清单，逐条获取 PDF 并核验结果。")
			ui.Spacer(c)
			favorite := slices.Contains(s.prefs.Favorites, tool.CustomsToolID)
			favoriteLabel := "收藏报关单下载"
			if favorite {
				favoriteLabel = "取消收藏报关单下载"
			}
			ui.Button(c, favoriteLabel).Selected(favorite).OnClick(func() { s.toggleFavorite(tool.CustomsToolID) })
			ui.Button(c, "返回工具中心").OnClick(func() { s.PauseCustoms(); s.page = "tools" })
		})
		zone := ui.Row(c).Gap(8).Children(func() {
			ui.TextInput(c, &a.file).Label("报关单编号清单").Placeholder("选择 .xlsx / .csv，编号须按文本填写").Grow(1).Height(36).Disabled(a.running).OnChange(func() { a.sheet = ""; s.invalidateCustoms() })
			ui.Button(c, "选择编号清单").Disabled(a.running || s.d.Customs == nil).OnClick(func() { s.pickCustoms("table") })
			ui.Button(c, "重新读取").Disabled(a.running || a.file == "").OnClick(s.loadCustoms)
			ui.PopoverMenuButton(c, "更多", func(m *ui.Menu) {
				if m.Item("另存编号模板…").Chosen() {
					s.saveCustoms("template")
				}
				m.Separator()
				if m.Item("导入任务快照…").Chosen() {
					s.pickCustoms("snapshot")
				}
				if m.Item("导出任务快照…").Disabled(a.snapshot == nil).Chosen() {
					s.saveCustoms("snapshot")
				}
				if m.Item("导出结果 CSV…").Disabled(a.snapshot == nil).Chosen() {
					s.saveCustoms("report")
				}
				m.Separator()
				if m.Item("打开上次导出位置").Disabled(a.lastExport == "" || s.d.OpenPath == nil).Chosen() {
					if err := s.d.OpenPath(filepath.Dir(a.lastExport)); err != nil {
						a.status = "无法打开导出位置"
					}
				}
			}).Disabled(a.running || s.d.Customs == nil)
		})
		if paths := zone.DroppedFiles(); len(paths) == 1 && !a.running {
			a.file, a.sheet = paths[0], ""
			s.loadCustoms()
		}
		ui.Row(c).Grow(1).MinHeight(0).Gap(16).AlignItems(ui.Stretch).Children(func() {
			panel(c.Key("customs-options"), p).Width(248).Shrink(0).Padding(16).Gap(8).Children(func() {
				ui.Text(c, "处理设置").FontSize(16).Bold()
				ui.Row(c).Gap(8).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, "编号列").FontSize(11).TextColor(p.Theme.TextMuted)
						ui.TextInput(c, &a.column).Label("报关单编号列").Height(30).Disabled(a.running).OnChange(s.invalidateCustoms)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, "跳过前几行").FontSize(11).TextColor(p.Theme.TextMuted)
						ui.TextInput(c, &a.skip).Label("清单跳过行数").Height(30).Disabled(a.running).OnChange(s.invalidateCustoms)
					})
				})
				ui.PopoverMenuButton(c, "选择工作表", func(m *ui.Menu) {
					if a.data == nil {
						m.Item("读取文件后选择").Disabled(true)
						return
					}
					for _, sheet := range a.data.Sheets {
						if m.Item(sheet).Radio(a.sheet == sheet).Chosen() {
							a.sheet = sheet
							s.loadCustoms()
						}
					}
				}).Disabled(a.running || a.data == nil)
				ui.Segmented(c, &a.mode, "手动确认", "浏览器辅助").Disabled(a.running).OnChange(s.reconfigureCustoms)
				ui.Text(c, "浏览器实际下载目录").FontSize(12).TextColor(p.Theme.TextMuted)
				ui.TextInput(c, &a.directory).Label("报关单下载目录").Placeholder("用于查找并核验 PDF").Height(34).Disabled(a.running).OnChange(s.reconfigureCustoms)
				ui.Button(c, "选择下载目录").Disabled(a.running || s.d.Customs == nil).OnClick(func() { s.pickCustoms("directory") })
				ui.Spacer(c)
				ui.Button(c, "高级设置").Disabled(a.running).OnClick(func() { a.advanced = true })
				ui.PrimaryButton(c, "开始处理").Disabled(a.running || a.snapshot == nil || len(a.snapshot.Records) == 0).OnClick(s.startCustoms)
			})
			ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Padding(16).Gap(10).Radius(12).Background(p.Theme.Surface).Border(1, p.Theme.Border).Children(func() {
				ui.Row(c).Gap(8).Children(func() {
					ui.Text(c, "编号清单与处理结果").FontSize(16).Bold().Grow(1)
					ui.Button(c, "导出结果").Height(28).Disabled(a.running || a.snapshot == nil).OnClick(func() { s.saveCustoms("report") })
				})
				if a.snapshot != nil {
					plan := a.snapshot.Plan
					if target, err := url.Parse(plan.Options.URL); err == nil {
						ui.Text(c, "目标站点："+target.Hostname()).FontSize(11).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…").Tooltip(plan.Options.URL)
					}
					ui.Textf(c, "有效 %d · 重复 %d · 异常 %d", len(plan.Items), plan.Duplicates, len(plan.Rejected)).FontSize(12).TextColor(p.Theme.TextMuted)
					if len(plan.Rejected) > 0 {
						ui.Checkbox(c, &a.allowValid, "已查看异常，仅处理有效项").Disabled(a.running)
						ui.PopoverMenuButton(c, "查看异常原因", func(m *ui.Menu) {
							for i, r := range plan.Rejected {
								if i >= 20 {
									m.Item("其余异常请对照原表修正").Disabled(true)
									break
								}
								m.Item(fmt.Sprintf("第 %d 行：%s", r.Row, r.Reason)).Disabled(true)
							}
						}).Height(26)
					}
				}
				ui.Row(c).Gap(8).Children(func() {
					ui.SearchField(c, &a.query).Label("搜索报关单编号").Placeholder("搜索编号、状态或原因…").Grow(1).OnChange(s.filterCustoms)
					ui.PopoverMenuButton(c, "筛选", func(m *ui.Menu) {
						for i, label := range []string{"全部", "PDF 已核验", "待确认 / 失败"} {
							if m.Item(label).Radio(a.filter == i).Chosen() {
								a.filter = i
								s.filterCustoms()
							}
						}
					}).Height(30)
				})
				if a.snapshot == nil || len(a.index) == 0 {
					ui.Column(c).Grow(1).MinHeight(0).Center().Gap(10).Children(func() {
						ui.Icon(c, documentIcon).Size(34, 34).TextColor(p.Theme.TextMuted)
						ui.Text(c, "先校验清单，再开始处理").FontSize(16).Bold()
						ui.Text(c, "编号以文本保留，下载以文件核验为准。").FontSize(12).TextColor(p.Theme.TextMuted)
					})
				} else {
					a.table.Selected = &a.selected
					a.table.Key = func(i int) any { return a.snapshot.Records[a.index[i]].Key }
					a.table.Label = func(i int) string { return a.snapshot.Records[a.index[i]].ID }
					ui.Table(c, &a.table, []ui.TableColumn{{Title: "来源行", Width: 65}, {Title: "编号"}, {Title: "状态", Width: 80}}, len(a.index), func(i, col int) {
						idx := a.index[i]
						r := a.snapshot.Records[idx]
						text := r.ID
						if col == 0 {
							text = fmt.Sprint(a.snapshot.Plan.Items[idx].Rows[0])
						}
						if col == 2 {
							text = string(r.State)
						}
						ui.Text(c, text).FontSize(12).SingleLine().Ellipsis("…").Tooltip(r.ID + "\n" + r.Note + "\n" + r.File)
					}).Grow(1).MinHeight(0).Label("报关单编号结果表")
				}
				if a.current >= 0 && a.snapshot != nil && a.current < len(a.snapshot.Records) {
					ui.Textf(c, "当前：%s", a.snapshot.Records[a.current].ID).FontSize(13).Bold().SingleLine()
					link := a.snapshot.Plan.URL(a.current)
					ui.Text(c, link).FontSize(11).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…").Tooltip(link)
					ui.Row(c).Gap(6).Children(func() {
						ui.Button(c, "打开当前链接").Height(28).OnClick(s.openCustomURL)
						ui.Button(c, "复制当前链接").Height(28).OnClick(func() { services.WriteClipboard(a.snapshot.Plan.URL(a.current)); a.status = "当前链接已复制" })
						ui.Button(c, "核验当前文件").Height(28).Disabled(!a.session).OnClick(func() { s.customCommand(string(customs.Check)) })
					})
				}
				ui.Text(c, customSummary(s.customFloat())).FontSize(11).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…")
			})
		})
		ui.Row(c).Gap(8).Children(func() {
			label := "暂停任务"
			if a.paused {
				label = "继续任务"
			}
			ui.Button(c, label).Disabled(!a.session).OnClick(func() {
				if a.paused {
					s.customCommand(string(customs.Resume))
				} else {
					s.PauseCustoms()
				}
			})
			ui.Button(c, "停止任务").Disabled(!a.running).OnClick(s.stopCustoms)
			ui.Button(c, "确认处理").Disabled(!a.session || a.current < 0).Tooltip("记录人工确认，不计为已核验下载").OnClick(func() { s.customCommand(string(customs.Confirm)) })
			ui.Button(c, "跳过当前").Disabled(!a.session || a.current < 0).OnClick(func() { s.customCommand(string(customs.Skip)) })
			ui.Spacer(c)
			associateLabel := "关联所选 PDF"
			if a.session {
				associateLabel = "关联当前 PDF"
			}
			ui.Button(c, associateLabel).Disabled(a.linkBusy || (!a.session && a.running) || a.snapshot == nil).OnClick(s.associateCustoms)
			if a.session {
				ui.Button(c, "重试当前").OnClick(func() { s.customCommand(string(customs.Retry)) })
			}
			ui.Button(c, "重试未完成").Disabled(a.running || a.snapshot == nil).OnClick(s.retryCustoms)
		})
		ui.Text(c, a.status).Label("报关单任务状态").Role(ui.RoleStatus).FontSize(12).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…").Tooltip(a.status)
	})
	ui.Modal(c, &a.advanced, func() {
		ui.Text(c, "报关单处理设置").FontSize(18).Bold()
		ui.Text(c, "下载地址模板 · {id} 为编号").FontSize(11).TextColor(p.Theme.TextMuted)
		ui.TextInput(c, &a.url).Label("报关单 URL 模板").Placeholder("HTTPS URL，路径中包含 {id}").Width(540).OnChange(s.reconfigureCustoms)
		ui.Row(c).Gap(8).Children(func() {
			ui.Column(c).Width(170).Gap(4).Children(func() {
				ui.Text(c, "发起间隔（ms）").FontSize(11).TextColor(p.Theme.TextMuted)
				ui.TextInput(c, &a.interval).Label("报关单发起间隔毫秒").Width(170).OnChange(s.reconfigureCustoms)
			})
			ui.Column(c).Width(170).Gap(4).Children(func() {
				ui.Text(c, "等待上限（ms）").FontSize(11).TextColor(p.Theme.TextMuted)
				ui.TextInput(c, &a.timeout).Label("报关单等待上限毫秒").Width(170).OnChange(s.reconfigureCustoms)
			})
			ui.PopoverMenuButton(c, "CSV 编码", func(m *ui.Menu) {
				for _, encoding := range []string{"UTF-8", "GB18030"} {
					if m.Item(encoding).Radio(a.encoding == encoding).Chosen() {
						a.encoding = encoding
						s.invalidateCustoms()
					}
				}
			})
		})
		ui.Text(c, "发起间隔 / 等待上限，单位 ms；超时会进入待确认。").FontSize(12).TextColor(p.Theme.TextMuted)
		ui.Checkbox(c, &a.strict, "按 18 位字母数字文本校验").OnClick(s.invalidateCustoms)
		ui.Checkbox(c, &a.dedupe, "合并相同编号").OnClick(s.invalidateCustoms)
		ui.Checkbox(c, &a.skipExisting, "核验并跳过已有 PDF").OnClick(s.reconfigureCustoms)
		ui.Row(c).Gap(8).Children(func() {
			name := "未选择浏览器"
			if a.browser >= 0 && a.browser < len(a.targets) {
				name = a.targets[a.browser].Title
			}
			ui.Text(c, name).FontSize(12).Grow(1).MaxWidth(350).SingleLine().Ellipsis("…")
			ui.Button(c, "选择浏览器窗口").Disabled(!browserassist.Supported()).OnClick(func() { a.advanced = false; s.listCustomBrowsers() })
		})
		ui.Text(c, "浏览器辅助需要已登录的 Chrome / Edge，认证由用户完成。").FontSize(12).TextColor(p.Theme.TextMuted)
		ui.Text(c, "请将 PDF 设为下载，关闭逐次保存询问，并选择相同的下载目录。").FontSize(12).TextColor(p.Theme.TextMuted)
		ui.Text(c, "先核验首条，再继续批量；停止后可从更多菜单导出恢复快照。").FontSize(12).TextColor(p.Theme.TextMuted)
		ui.Button(c, "完成处理设置").OnClick(func() { a.advanced = false })
	})
	ui.Modal(c, &a.browserOpen, func() {
		ui.Text(c, "选择准确的浏览器窗口").FontSize(18).Bold()
		if len(a.targets) == 0 {
			ui.Text(c, "没有可用的 Chrome / Edge 窗口")
		}
		ui.Scroll(c).Width(540).Height(float32(max(42, min(240, len(a.targets)*42)))).Gap(6).Children(func() {
			for i, t := range a.targets {
				ui.Button(c.Key(t.Handle), fmt.Sprintf("%s · %s · PID %d", t.Title, t.Process, t.PID)).OnClick(func() {
					a.browser = i
					a.browserOpen = false
					a.status = "已绑定所选浏览器；开始前再次核实前台"
				})
			}
		})
		ui.Button(c, "取消浏览器选择").OnClick(func() { a.browserOpen = false })
	})
	c.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
		if !a.advanced && !a.browserOpen {
			s.startCustoms()
		}
	})
}

func CustomsFloatView(v *CustomsFloat, command func(string)) func(*ui.Context) {
	return func(c *ui.Context) {
		dark := c.Theme().Dark
		if v.Theme == "light" {
			dark = false
		} else if v.Theme == "dark" {
			dark = true
		}
		p := palette(dark)
		c.SetTheme(&p.Theme)
		ui.Column(c).Fill().Padding(14).Gap(8).Radius(12).Background(p.Theme.Surface).Border(1, p.Theme.Border).Children(func() {
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, "报关单下载").Bold().Grow(1)
				ui.Button(c, "查看").Height(24).OnClick(func() { command("show") })
				ui.Textf(c, "%d / %d", v.Completed, v.Total).FontSize(12).TextColor(p.Theme.TextMuted)
			})
			id := v.ID
			if id == "" {
				id = "等待编号"
			}
			ui.Text(c, id).FontSize(14).Bold().SingleLine().Ellipsis("…")
			ui.Text(c, v.Status).FontSize(11).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…").Tooltip(v.Status)
			ui.Text(c, customSummary(*v)).FontSize(11).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…")
			value := float64(0)
			if v.Total > 0 {
				value = float64(v.Completed) / float64(v.Total)
			}
			ui.Progress(c, value).Height(4).Label("报关单悬浮进度")
			ui.Row(c).Gap(8).Children(func() {
				label, action := "暂停", string(customs.Pause)
				if v.Paused {
					label, action = "继续", string(customs.Resume)
				}
				ui.Button(c, label).Grow(1).OnClick(func() { command(action) })
				ui.Button(c, "停止").Grow(1).OnClick(func() { command("stop") })
			})
		})
	}
}
