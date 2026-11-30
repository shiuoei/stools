package desktop

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool"
	"github.com/shiuoei/stools/internal/tool/portscan"
)

func (s *Shell) portPage(c *ui.Context, p Palette) {
	a := &s.ports
	services := c.Services()
	ui.Column(c).Fill().Gap(12).Children(func() {
		ui.Row(c).Gap(8).Children(func() {
			header(c, "端口检测", "检测目标 TCP 端口，查看本机监听与连接。")
			ui.Spacer(c)
			favorite := slices.Contains(s.prefs.Favorites, tool.PortsToolID)
			label := "收藏端口检测"
			if favorite {
				label = "取消收藏端口检测"
			}
			ui.Button(c, label).Selected(favorite).OnClick(func() { s.toggleFavorite(tool.PortsToolID) })
			ui.Button(c, "返回工具中心").OnClick(func() { s.leavePorts(); s.page = "tools" })
		})
		ui.Row(c).Gap(8).Children(func() {
			for i, label := range []string{"目标检测", "本机端口"} {
				ui.Button(c.Key(label), label).Selected(a.view == i).OnClick(func() {
					if a.view != i {
						s.switchPortView(i)
					}
				})
			}
			ui.Spacer(c)
			ui.Text(c, "TCP connect · 结果仅在本次会话保留").FontSize(11).TextColor(p.Theme.TextMuted)
		})
		if a.view == 0 {
			s.portTargetView(c, p, services)
		} else {
			s.portLocalView(c, p, services)
		}
		ui.Text(c, a.status).Label("端口检测状态").Role(ui.RoleStatus).FontSize(12).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…").Tooltip(a.status)
	})
	ui.Modal(c, &a.advanced, func() {
		ui.Text(c, "检测设置").FontSize(18).Bold()
		for _, f := range []struct {
			label string
			value *string
		}{{"每端点超时（50–10000 ms）", &a.timeout}, {"最大并发（1–254）", &a.concurrency}, {"每秒启动上限（1–1000）", &a.rate}} {
			ui.Text(c, f.label).FontSize(12)
			ui.TextInput(c, f.value).Label(f.label).Width(340).Disabled(a.running)
		}
		ui.Text(c, "并发与启动速率分别限制，超时不等于关闭。").FontSize(12).TextColor(p.Theme.TextMuted)
		if a.mode == 1 {
			ui.Text(c, "/24 主机尾号范围（可选）").FontSize(12)
			ui.Row(c).Gap(8).Children(func() {
				ui.TextInput(c, &a.start).Label("起始主机尾号").Placeholder("起点 1").Width(166).Disabled(a.running).OnChange(s.portEdited)
				ui.TextInput(c, &a.end).Label("结束主机尾号").Placeholder("终点 254").Width(166).Disabled(a.running).OnChange(s.portEdited)
			})
		}
		ui.Button(c, "完成设置").OnClick(func() { a.advanced = false })
	})
	ui.Modal(c, &a.networkOpen, func() {
		ui.Text(c, "选择本机网段").FontSize(18).Bold()
		ui.Text(c, "仅填入目标，点击开始检测才发起连接。").FontSize(12)
		ui.Scroll(c).Width(360).Height(float32(min(240, len(a.networks)*42))).Gap(8).Children(func() {
			for _, prefix := range a.networks {
				ui.Button(c.Key(prefix), prefix).OnClick(func() { a.target = prefix; a.start, a.end = "", ""; a.networkOpen = false; s.portEdited() })
			}
		})
		ui.Button(c, "取消网段选择").OnClick(func() { a.networkOpen = false })
	})
	c.OnShortcut(ui.Cmd, ui.KeyEnter, func() {
		if a.advanced || a.networkOpen {
			return
		}
		if a.view == 0 {
			s.startPorts()
		} else {
			s.refreshPorts(false)
		}
	})
	c.OnShortcut(0, ui.KeyEscape, func() {
		if !a.advanced && !a.networkOpen {
			s.stopPorts()
		}
	})
}

func (s *Shell) portTargetView(c *ui.Context, p Palette, services ui.Services) {
	a := &s.ports
	ui.Row(c).Grow(1).MinHeight(0).Gap(16).AlignItems(ui.Stretch).Children(func() {
		panel(c.Key("port-options"), p).Width(248).Shrink(0).Gap(10).Children(func() {
			ui.Text(c, "检测目标").FontSize(16).Bold()
			ui.Row(c).Gap(6).Children(func() {
				ui.Segmented(c, &a.mode, "单主机", "网段").Grow(1).Disabled(a.running).OnChange(func() { a.target, a.start, a.end = "", "", ""; s.portEdited() })
				if a.mode == 1 {
					ui.ButtonBase(c).Size(32, 32).Radius(8).Label("使用本机网段").Tooltip("读取网卡，选择本机网段").Disabled(a.running || s.d.Ports == nil || s.d.Ports.Networks == nil).Children(func() { ui.Icon(c, networkIcon).Size(17, 17) }).OnClick(s.readPortNetworks)
				}
			})
			placeholder := "192.168.1.10"
			if a.mode == 1 {
				placeholder = "192.168.1.0/24"
			}
			ui.TextInput(c, &a.target).Label("检测目标地址").Placeholder(placeholder).Height(36).Disabled(a.running).OnChange(s.portEdited)
			ui.Text(c, "端口列表").FontSize(12).TextColor(p.Theme.TextMuted)
			ui.TextInput(c, &a.ports).Label("检测端口列表").Placeholder("22,80,443,8000-8100").Height(36).Disabled(a.running).OnChange(s.portEdited)
			ui.PopoverMenuButton(c, "常用端口组合", func(m *ui.Menu) {
				for _, v := range []struct{ name, value string }{{"Web · 80,443,8080,8443", "80,443,8080,8443"}, {"远程连接 · 22,3389,5900", "22,3389,5900"}, {"全部 TCP · 1-65535", "1-65535"}} {
					if m.Item(v.name).Chosen() {
						a.ports = v.value
					}
				}
			}).Disabled(a.running)
			ui.Text(c, s.portBudget()).FontSize(12).TextColor(p.Theme.TextMuted).MaxLines(3)
			ui.Spacer(c)
			ui.Button(c, "高级设置").Disabled(a.running).OnClick(func() { a.advanced = true })
			ui.PrimaryButton(c, "开始检测").Disabled(a.running || strings.TrimSpace(a.target) == "" || s.d.Ports == nil).OnClick(s.startPorts)
			ui.Button(c, "停止检测").Disabled(!a.running || a.stopping).OnClick(s.stopPorts)
		})
		ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Padding(16).Gap(10).Radius(12).Background(p.Theme.Surface).Border(1, p.Theme.Border).Children(func() {
			ui.Row(c).Gap(8).Children(func() {
				ui.Text(c, "检测结果").FontSize(16).Bold().Grow(1)
				ui.Button(c, "复制检测结果").Height(28).Disabled(a.running || a.filtering || a.result == nil).OnClick(func() { s.copyPorts(services) })
				ui.PopoverMenuButton(c, "导出报告", func(m *ui.Menu) {
					if m.Item("当前筛选 · TXT").Chosen() {
						s.exportPorts(false)
					}
					if m.Item("当前筛选 · CSV").Chosen() {
						s.exportPorts(true)
					}
				}).Height(28).Disabled(a.running || a.filtering || a.result == nil)
			})
			st := a.stats
			if a.result != nil {
				ui.Textf(c, "结果目标：%s · %d 个端口", a.result.Plan.Options().Target, a.result.Plan.Ports()).FontSize(11).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…")
			}
			ui.Textf(c, "开放 %d  ·  拒绝 %d  ·  超时 %d  ·  其他 %d", st.Counts[portscan.Open], st.Counts[portscan.Refused], st.Counts[portscan.TimedOut], st.Counts[portscan.Unreachable]+st.Counts[portscan.Failed]).FontSize(12).TextColor(p.Theme.TextMuted)
			ui.SearchField(c, &a.query).Label("搜索检测结果").Placeholder("搜索 IP、端口或状态…").OnChange(s.filterPorts)
			ui.Segmented(c, &a.filter, "开放", "全部", "超时", "拒绝").OnChange(s.filterPorts)
			if len(a.index) == 0 {
				portEmpty(c, p, "等待检测结果", "没有开放项不代表主机离线；超时表示结果未确定。")
			} else {
				a.table.Key = func(i int) any { return a.index[i] }
				a.table.Label = func(i int) string { return a.result.Plan.Endpoint(a.index[i]).String() }
				a.table.Sort = &a.sort
				cols := []ui.TableColumn{{Title: "IP / 端口", ID: "endpoint", Sortable: true}, {Title: "状态", ID: "status", Width: 80, Sortable: true}, {Title: "连接耗时", ID: "latency", Width: 95, Sortable: true}}
				ui.Table(c, &a.table, cols, len(a.index), func(i, col int) {
					idx := a.index[i]
					out := a.result.Outcomes[idx]
					text := a.result.Plan.Endpoint(idx).String()
					if col == 1 {
						text = out.State.String()
					}
					if col == 2 {
						text = "—"
						if out.State == portscan.Open {
							text = fmt.Sprintf("%.2f ms", float64(out.Micros)/1000)
						}
					}
					ui.Text(c, text).FontSize(12).SingleLine().Ellipsis("…").Tooltip(text)
				}).Grow(1).MinHeight(0).Label("端口检测结果表").OnChange(func() {
					if a.appliedSort != a.sort {
						s.filterPorts()
					}
				})
			}
			value := float64(0)
			if st.Total > 0 {
				value = float64(st.Completed) / float64(st.Total)
			}
			ui.Progress(c, value).Height(4).Label("端口检测进度")
			progressText := fmt.Sprintf("已完成 %d / %d · 进行中 %d · 未启动 %d", st.Completed, st.Total, st.Inflight(), st.Total-st.Started)
			if !a.running && st.Inflight() > 0 {
				progressText = fmt.Sprintf("离开时快照 · 已记录 %d / %d · 其余未记录终态", st.Completed, st.Total)
			}
			ui.Text(c, progressText).FontSize(11).TextColor(p.Theme.TextMuted)
		})
	})
}

func (s *Shell) portBudget() string {
	if strings.TrimSpace(s.ports.target) == "" {
		return "支持 IPv4 地址与网段\n仅检测所选 TCP 端口"
	}
	o, err := s.portOptions()
	if err != nil {
		return err.Error()
	}
	p, err := portscan.Build(o)
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("%d 台主机 × %d 个端口\n共 %d 次 TCP 连接检测", p.Hosts(), p.Ports(), p.Count())
}
func portEmpty(c *ui.Context, p Palette, title, subtitle string) {
	ui.Column(c).Grow(1).MinHeight(0).Center().Gap(10).Children(func() {
		ui.Icon(c, networkIcon).Size(32, 32).TextColor(p.Theme.TextMuted)
		ui.Text(c, title).FontSize(16).Bold()
		ui.Text(c, subtitle).FontSize(12).TextColor(p.Theme.TextMuted).MaxLines(2)
	})
}

func (s *Shell) portLocalView(c *ui.Context, p Palette, services ui.Services) {
	a := &s.ports
	ui.Column(c).Grow(1).MinHeight(0).Padding(16).Gap(12).Radius(12).Background(p.Theme.Surface).Border(1, p.Theme.Border).Children(func() {
		if s.d.Ports == nil || !s.d.Ports.LocalSupported {
			portEmpty(c, p, "当前平台尚未适配本机端口", "目标检测仍可使用。")
			return
		}
		ui.Row(c).Gap(8).Children(func() {
			title := "本机监听端口"
			if a.detail {
				title = "本机端口的连接"
			}
			ui.Text(c, title).FontSize(16).Bold().Grow(1)
			ui.Button(c, "刷新一次").Disabled(a.running).OnClick(func() { s.refreshPorts(false) })
			ui.Button(c, "复制本机结果").Disabled(a.running || len(a.localRows) == 0).OnClick(func() { s.copyPorts(services) })
		})
		ui.Row(c).Gap(8).Children(func() {
			ui.SearchField(c, &a.query).Label("搜索本机端口").Placeholder("搜索端口、IP、进程或 PID…").Grow(1).OnChange(s.filterPorts)
			if !a.detail {
				ui.Button(c, "查看所选连接").Disabled(a.selected < 0 || a.selected >= len(a.localRows) || a.running).OnClick(func() {
					row := a.localRows[a.selected]
					a.listenTarget = row.Local.String()
					a.detail = true
					a.query = ""
					a.table = ui.ListState{}
					s.filterPorts()
				})
			} else {
				ui.Button(c, "返回监听列表").Disabled(a.running).OnClick(func() { a.detail = false; a.query = ""; a.table = ui.ListState{}; s.filterPorts() })
			}
		})
		ui.Row(c).Gap(8).Children(func() {
			ui.TextInput(c, &a.listenTarget).Label("本机监听地址").Placeholder("0.0.0.0:8080 或 [::]:8080").Grow(1).Disabled(a.running)
			ui.Button(c, "按地址查看连接").Disabled(a.running).OnClick(func() {
				if ep, err := netip.ParseAddrPort(a.listenTarget); err != nil || ep.Port() == 0 {
					a.status = "请输入有效的本机 IP:端口"
				} else {
					a.detail = true
					a.query = ""
					s.filterPorts()
					s.refreshPorts(false)
				}
			})
		})
		if a.detail {
			ui.Row(c).Gap(8).Children(func() {
				ui.Checkbox(c, &a.loopback, "包含本机回环").OnClick(s.filterPorts)
				ui.Checkbox(c, &a.allStates, "全部连接状态").OnClick(s.filterPorts)
				ui.Spacer(c)
				ui.TextInput(c, &a.interval).Label("自动刷新间隔毫秒").Width(78).Disabled(a.running)
				ui.Text(c, "ms").FontSize(12)
				if a.monitor {
					ui.Button(c, "停止刷新").Disabled(a.stopping).OnClick(s.stopPorts)
				} else {
					ui.Button(c, "自动刷新").Disabled(a.running).OnClick(func() { s.refreshPorts(true) })
				}
			})
		}
		if len(a.localRows) == 0 {
			portEmpty(c, p, "没有可显示的本机记录", "点击刷新读取快照，或调整搜索与连接筛选。")
		} else {
			a.table.Selected = &a.selected
			a.table.Key = func(i int) any { return a.localRows[i].Key() }
			a.table.Label = func(i int) string { return a.localRows[i].Local.String() }
			cols := []ui.TableColumn{{Title: "本地端点"}, {Title: "本机进程"}, {Title: "PID", Width: 65}}
			if a.detail {
				cols = []ui.TableColumn{{Title: "远端端点"}, {Title: "本机进程"}, {Title: "PID", Width: 65}, {Title: "状态", Width: 115}}
			}
			ui.Table(c, &a.table, cols, len(a.localRows), func(i, col int) {
				row := a.localRows[i]
				text := row.Local.String()
				if a.detail && col == 0 {
					text = row.Remote.String()
				}
				if col == 1 {
					text = row.Process()
				}
				if col == 2 {
					text = strconv.FormatUint(uint64(row.PID), 10)
				}
				if col == 3 {
					text = row.State.String()
				}
				tip := row.Local.String() + " → " + row.Remote.String() + "\n本机进程：" + row.Process()
				ui.Text(c, text).FontSize(12).SingleLine().Ellipsis("…").Tooltip(tip)
			}).Grow(1).MinHeight(0).Label("本机 TCP 表")
		}
		ui.Text(c, "本机 PID 属于本机连接；快照无法识别远端主机的进程。").FontSize(11).TextColor(p.Theme.TextMuted)
	})
}
