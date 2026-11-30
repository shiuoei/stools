package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/netstate"
	"github.com/shiuoei/stools/internal/settings"
	"github.com/shiuoei/stools/internal/tool/portscan"
)

type PortActions struct {
	Engine         portscan.Engine
	Local          netstate.Source
	LocalSupported bool
	Export         func(context.Context, *portscan.Result, []int, bool, func(string, error))
	Networks       func(context.Context) ([]string, error)
}
type portState struct {
	view, mode, filter                                              int
	target, ports, start, end, timeout, concurrency, rate, interval string
	query, status                                                   string
	running, stopping, monitor, advanced                            bool
	job                                                             uint64
	cancel                                                          context.CancelFunc
	result                                                          *portscan.Result
	index                                                           []int
	filterExtra                                                     []int
	stats                                                           portscan.Stats
	table                                                           ui.ListState
	sort                                                            ui.SortOrder
	appliedSort                                                     ui.SortOrder
	filterJob                                                       uint64
	filterCancel                                                    context.CancelFunc
	filtering                                                       bool
	snapshot                                                        netstate.Snapshot
	localRows                                                       []netstate.Row
	selected                                                        int
	detail                                                          bool
	listenTarget                                                    string
	loopback, allStates                                             bool
	networkOpen                                                     bool
	networks                                                        []string
}

func newPortState(p settings.PortPreferences) portState {
	if p.Validate() != nil {
		p = settings.DefaultPorts()
	}
	return portState{ports: "22,80,443", timeout: strconv.Itoa(p.TimeoutMS), concurrency: strconv.Itoa(p.Concurrency), rate: strconv.Itoa(p.Rate), interval: strconv.Itoa(p.IntervalMS), status: "填写目标和端口，点击开始检测", selected: -1, sort: ui.SortOrder{Column: "endpoint"}}
}

type portMessage struct {
	update   portscan.Update
	snapshot *netstate.Snapshot
	notice   string
}
type portOutcome struct {
	result   *portscan.Result
	text     string
	networks []string
}

func (s *Shell) portWork(stage string, work func(context.Context, func(portMessage)) (portOutcome, error), done func(portOutcome, error)) {
	a := &s.ports
	if s.closed || a.running {
		return
	}
	if !s.portActive.CompareAndSwap(false, true) {
		a.status = "上一任务正在收尾，请稍后重试"
		return
	}
	if a.filterCancel != nil {
		a.filterCancel()
	}
	a.filterJob++
	a.filtering = false
	a.filterExtra = nil
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.job++
	id := a.job
	a.running, a.stopping, a.status = true, false, stage
	dispatch := s.d.Dispatch
	s.portWorkers.Add(1)
	go func() {
		defer s.portWorkers.Done()
		defer cancel()
		var mu sync.Mutex
		var pending bool
		var batch portMessage
		emit := func(m portMessage) {
			mu.Lock()
			batch.update.Stats = m.update.Stats
			batch.update.Changes = append(batch.update.Changes, m.update.Changes...)
			if m.snapshot != nil {
				batch.snapshot = m.snapshot
			}
			if m.notice != "" {
				batch.notice = m.notice
			}
			if pending {
				mu.Unlock()
				return
			}
			pending = true
			mu.Unlock()
			dispatch(func() {
				mu.Lock()
				m := batch
				batch = portMessage{}
				pending = false
				mu.Unlock()
				if s.closed || a.job != id || !a.running {
					return
				}
				if a.view == 0 && a.result != nil {
					a.stats = m.update.Stats
					for _, c := range m.update.Changes {
						a.result.Outcomes[c.Index] = c.Outcome
						if a.filtering {
							a.filterExtra = append(a.filterExtra, c.Index)
						} else if portMatches(a.result, c.Index, a.filter, a.query) {
							a.index = append(a.index, c.Index)
						}
					}
				}
				if m.snapshot != nil {
					a.snapshot = *m.snapshot
					s.filterPorts()
				}
				if m.notice != "" {
					a.status = m.notice
				}
			})
		}
		out, err := runPortWork(ctx, emit, work)
		s.portActive.Store(false)
		dispatch(func() {
			if s.closed || a.job != id {
				return
			}
			a.running, a.stopping, a.monitor = false, false, false
			done(out, err)
		})
	}()
}
func runPortWork(ctx context.Context, emit func(portMessage), fn func(context.Context, func(portMessage)) (portOutcome, error)) (out portOutcome, err error) {
	defer func() {
		if recover() != nil {
			out = portOutcome{}
			err = errors.New("端口检测异常，任务已停止")
		}
	}()
	return fn(ctx, emit)
}
func (s *Shell) WaitPorts() { s.portWorkers.Wait() }
func (s *Shell) leavePorts() {
	a := &s.ports
	if a.cancel != nil {
		a.cancel()
	}
	if a.filterCancel != nil {
		a.filterCancel()
	}
	a.job++
	a.filterJob++
	a.running, a.stopping, a.monitor, a.filtering = false, false, false, false
	if a.result != nil && a.result.Ended.IsZero() {
		a.result.Ended = time.Now()
		a.result.Err = context.Canceled
		a.result.Stats = a.stats
		a.status = "已离开工具，检测已取消，保留离开时的部分结果"
	}
}
func (s *Shell) stopPorts() {
	a := &s.ports
	if !a.running {
		return
	}
	a.stopping = true
	a.monitor = false
	a.status = "正在停止…"
	if a.cancel != nil {
		a.cancel()
	}
}
func (s *Shell) switchPortView(view int) {
	s.leavePorts()
	s.ports.view = view
	s.ports.query = ""
	s.ports.detail = false
	s.ports.table = ui.ListState{}
	s.filterPorts()
}

func (s *Shell) portOptions() (portscan.Options, error) {
	a := &s.ports
	o := portscan.DefaultOptions()
	o.Target, o.Ports = a.target, a.ports
	values := []struct {
		text  string
		value *int
	}{{a.concurrency, &o.Concurrency}, {a.rate, &o.Rate}}
	for _, v := range values {
		n, e := strconv.Atoi(v.text)
		if e != nil {
			return o, errors.New("并发和速率必须为整数")
		}
		*v.value = n
	}
	n, e := strconv.Atoi(a.timeout)
	if e != nil || n < 50 || n > 10000 {
		return o, errors.New("超时必须为 50–10000 ms 的整数")
	}
	o.Timeout = time.Duration(n) * time.Millisecond
	if a.mode == 1 && (a.start != "" || a.end != "") {
		o.Start, e = strconv.Atoi(a.start)
		if e != nil {
			return o, errors.New("请填写完整的主机尾号范围")
		}
		o.End, e = strconv.Atoi(a.end)
		if e != nil {
			return o, errors.New("请填写完整的主机尾号范围")
		}
	}
	if a.mode == 0 {
		addr, err := netip.ParseAddr(strings.TrimSpace(a.target))
		if err != nil || !addr.Is4() {
			return o, errors.New("单主机请输入完整 IPv4 地址，网段请切换目标类型")
		}
	}
	return o, nil
}

func (s *Shell) readPortNetworks() {
	a := &s.ports
	if a.running || s.d.Ports == nil || s.d.Ports.Networks == nil {
		return
	}
	read := s.d.Ports.Networks
	s.portWork("正在读取网卡配置…", func(ctx context.Context, _ func(portMessage)) (portOutcome, error) {
		networks, err := read(ctx)
		return portOutcome{networks: networks}, err
	}, func(out portOutcome, err error) {
		if err != nil {
			a.status = "读取网卡失败"
			return
		}
		a.networks = out.networks
		a.networkOpen = len(out.networks) > 0
		a.status = "请选择本机网段；这一步不会进行网络探测"
		if len(out.networks) == 0 {
			a.status = "没有可用 IPv4 网段"
		}
	})
}

func (s *Shell) portEdited() {
	if s.ports.result != nil {
		s.ports.status = "参数已更改 · 当前表格仍为上次任务结果"
	}
}
func (s *Shell) savePortPreferences() {
	a := &s.ports
	p := s.prefs.Ports
	if v, e := strconv.Atoi(a.timeout); e == nil {
		p.TimeoutMS = v
	}
	if v, e := strconv.Atoi(a.concurrency); e == nil {
		p.Concurrency = v
	}
	if v, e := strconv.Atoi(a.rate); e == nil {
		p.Rate = v
	}
	if v, e := strconv.Atoi(a.interval); e == nil {
		p.IntervalMS = v
	}
	if p.Validate() != nil {
		return
	}
	s.prefs.Ports = p
	if s.d.SavePreferences != nil {
		s.d.SavePreferences(s.prefs.Clone(), func(err error) {
			if !s.closed && err != nil {
				s.launcherStatus = "端口偏好保存失败，本次会话仍可使用"
			}
		})
	}
}
func (s *Shell) startPorts() {
	a := &s.ports
	if a.running || s.portActive.Load() || s.d.Ports == nil {
		return
	}
	o, err := s.portOptions()
	if err != nil {
		a.status = err.Error()
		return
	}
	plan, err := portscan.Build(o)
	if err != nil {
		a.status = err.Error()
		return
	}
	if a.filterCancel != nil {
		a.filterCancel()
	}
	a.filterJob++
	a.filtering = false
	a.result = &portscan.Result{Plan: plan, Outcomes: make([]portscan.Outcome, plan.Count()), Started: time.Now()}
	a.index = nil
	a.stats = portscan.Stats{Total: plan.Count()}
	a.table = ui.ListState{}
	s.savePortPreferences()
	engine := s.d.Ports.Engine
	s.portWork("正在检测 · 结果按发现顺序追加", func(ctx context.Context, emit func(portMessage)) (portOutcome, error) {
		r := engine.Run(ctx, plan, func(u portscan.Update) { emit(portMessage{update: u}) })
		return portOutcome{result: r}, r.Err
	}, func(out portOutcome, err error) {
		if out.result != nil {
			a.result = out.result
			a.stats = out.result.Stats
			s.filterPorts()
		}
		a.status = "检测完成"
		if errors.Is(err, context.Canceled) {
			a.status = "已取消 · 保留部分结果"
		} else if err != nil {
			a.status = err.Error()
		}
	})
}
func (s *Shell) refreshPorts(auto bool) {
	a := &s.ports
	if a.running || s.portActive.Load() || s.d.Ports == nil || s.d.Ports.Local == nil {
		return
	}
	n, err := strconv.Atoi(a.interval)
	if err != nil || n < 500 || n > 30000 {
		a.status = "刷新间隔应为 500–30000 ms"
		return
	}
	if a.detail {
		if _, err := netip.ParseAddrPort(a.listenTarget); err != nil {
			a.status = "监听地址应为 IP:端口，IPv6 使用 [地址]:端口"
			return
		}
	}
	source, interval := s.d.Ports.Local, time.Duration(n)*time.Millisecond
	a.monitor = auto
	s.savePortPreferences()
	s.portWork("正在读取本机 TCP 表…", func(ctx context.Context, emit func(portMessage)) (portOutcome, error) {
		for {
			snap, err := source.Read(ctx)
			if ctx.Err() != nil {
				return portOutcome{}, ctx.Err()
			}
			if err != nil {
				if !auto {
					return portOutcome{}, err
				}
				emit(portMessage{notice: "刷新失败：" + err.Error() + " · 上次快照已过期"})
			} else {
				notice := "本机快照 · " + snap.At.Format("15:04:05")
				if snap.Warning != "" {
					notice += " · " + snap.Warning
				}
				emit(portMessage{snapshot: &snap, notice: notice})
			}
			if !auto {
				return portOutcome{}, nil
			}
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return portOutcome{}, ctx.Err()
			case <-timer.C:
			}
		}
	}, func(_ portOutcome, err error) {
		if err != nil {
			if errors.Is(err, context.Canceled) {
				a.status = "已停止自动刷新 · 保留最后快照"
			} else {
				a.status = "读取失败：" + err.Error() + " · 上次快照已过期"
			}
		}
	})
}
func portMatches(r *portscan.Result, i, filter int, query string) bool {
	v := r.Outcomes[i]
	if filter == 0 && v.State != portscan.Open {
		return false
	}
	if filter == 2 && v.State != portscan.TimedOut {
		return false
	}
	if filter == 3 && v.State != portscan.Refused {
		return false
	}
	if query == "" {
		return true
	}
	return strings.Contains(strings.ToLower(r.Plan.Endpoint(i).String()+" "+v.State.String()), strings.ToLower(query))
}

// Sorting and filtering run on immutable snapshots; UI does not walk a million rows.
func (s *Shell) filterPorts() {
	a := &s.ports
	if a.filterCancel != nil {
		a.filterCancel()
	}
	a.filterJob++
	id, job := a.filterJob, a.job
	ctx, cancel := context.WithCancel(context.Background())
	a.filterCancel = cancel
	a.filtering = true
	a.filterExtra = nil
	a.appliedSort = a.sort
	view, filter, query, order := a.view, a.filter, a.query, a.sort
	onlyCompleted := a.running && view == 0
	r := a.result
	if r != nil && a.running && view == 0 {
		copyResult := *r
		copyResult.Outcomes = slices.Clone(r.Outcomes)
		r = &copyResult
	}
	snap, detail, target, loopback, all := a.snapshot, a.detail, a.listenTarget, a.loopback, a.allStates
	selectedKey := ""
	if a.selected >= 0 && a.selected < len(a.localRows) {
		selectedKey = a.localRows[a.selected].Key()
	}
	dispatch := s.d.Dispatch
	s.portWorkers.Add(1)
	go func() {
		defer s.portWorkers.Done()
		defer cancel()
		var indices []int
		var rows []netstate.Row
		selected := -1
		if view == 0 && r != nil {
			for i := range r.Outcomes {
				if i%1024 == 0 && ctx.Err() != nil {
					return
				}
				if (!onlyCompleted || r.Outcomes[i].State != portscan.Unstarted) && portMatches(r, i, filter, query) {
					indices = append(indices, i)
				}
			}
			slices.SortFunc(indices, func(i, j int) int {
				c := i - j
				if order.Column == "status" {
					c = int(r.Outcomes[i].State) - int(r.Outcomes[j].State)
				} else if order.Column == "latency" {
					c = int(r.Outcomes[i].Micros) - int(r.Outcomes[j].Micros)
				}
				if c == 0 {
					c = i - j
				}
				if order.Descending {
					return -c
				}
				return c
			})
		} else if view == 1 {
			if detail {
				ep, err := netip.ParseAddrPort(target)
				if err == nil {
					rows = netstate.Connections(snap, ep, 0, loopback, all)
				}
			} else {
				rows = netstate.Listeners(snap)
			}
			rows = slices.DeleteFunc(rows, func(r netstate.Row) bool {
				return !strings.Contains(strings.ToLower(r.Local.String()+" "+r.Remote.String()+" "+r.Process()+" "+strconv.FormatUint(uint64(r.PID), 10)), strings.ToLower(query))
			})
			for i, row := range rows {
				if row.Key() == selectedKey {
					selected = i
					break
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		dispatch(func() {
			if s.closed || a.filterJob != id || a.job != job {
				return
			}
			a.filtering = false
			for _, i := range a.filterExtra {
				if portMatches(a.result, i, a.filter, a.query) {
					indices = append(indices, i)
				}
			}
			a.filterExtra = nil
			a.index = indices
			a.localRows = rows
			a.selected = selected
		})
	}()
}

func (s *Shell) copyPorts(services ui.Services) {
	a := &s.ports
	if a.running {
		return
	}
	r, indices := a.result, slices.Clone(a.index)
	if a.view == 1 {
		var b strings.Builder
		for _, row := range a.localRows {
			fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%d\n", row.Local, row.Remote, row.State, row.Process(), row.PID)
		}
		services.WriteClipboard(b.String())
		a.status = "结果已复制"
		return
	}
	if r == nil {
		return
	}
	s.portWork("正在整理复制内容…", func(ctx context.Context, _ func(portMessage)) (portOutcome, error) {
		var b bytes.Buffer
		err := portscan.WriteReport(ctx, &b, r, indices, false)
		return portOutcome{text: b.String()}, err
	}, func(out portOutcome, err error) {
		if err != nil {
			a.status = err.Error()
			return
		}
		services.WriteClipboard(out.text)
		a.status = "结果已复制"
	})
}

func (s *Shell) exportPorts(csvFormat bool) {
	a := &s.ports
	if a.running || a.result == nil || s.d.Ports == nil || s.d.Ports.Export == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.job++
	id := a.job
	a.running = true
	s.d.Ports.Export(ctx, a.result, slices.Clone(a.index), csvFormat, func(path string, err error) {
		cancel()
		if s.closed || a.job != id {
			return
		}
		a.running = false
		if err != nil {
			a.status = "导出失败：" + err.Error()
		} else if path == "" {
			a.status = "已取消导出"
		} else {
			a.status = "已导出当前筛选结果"
		}
	})
}
