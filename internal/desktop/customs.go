package desktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/browserassist"
	"github.com/shiuoei/stools/internal/pdfcheck"
	"github.com/shiuoei/stools/internal/tabular"
	"github.com/shiuoei/stools/internal/tool/customs"
)

type CustomsActions struct {
	Pick      func(context.Context, string, func(string, error))
	Save      func(context.Context, string, customs.Snapshot, func(string, error))
	Begin     func(bool, CustomsFloat, func(string)) error
	Update    func(CustomsFloat)
	End       func()
	OpenURL   func(string) error
	Associate func(context.Context, func(pdfcheck.Evidence, error))
	Downloads string
}
type customsState struct {
	file, sheet, column, skip, encoding, directory, url, interval, timeout, query, status string
	mode, filter, selected, browser                                                       int
	dedupe, strict, skipExisting, advanced, browserOpen, allowValid                       bool
	running, session, paused                                                              bool
	linkBusy                                                                              bool
	lastExport                                                                            string
	ctx                                                                                   context.Context
	job                                                                                   uint64
	cancel                                                                                context.CancelFunc
	control                                                                               *customs.Control
	data                                                                                  *tabular.Data
	snapshot                                                                              *customs.Snapshot
	index                                                                                 []int
	table                                                                                 ui.ListState
	current                                                                               int
	targets                                                                               []browserassist.Target
}

func newCustomsState() customsState {
	return customsState{column: "A", skip: "2", encoding: "UTF-8", url: customs.DefaultURL, interval: "4000", timeout: "60000", dedupe: true, strict: true, skipExisting: true, status: "选择编号清单，先校验再处理", selected: -1, browser: -1, current: -1}
}

type customsOutcome struct {
	data     *tabular.Data
	snapshot *customs.Snapshot
	targets  []browserassist.Target
	evidence pdfcheck.Evidence
}

func (s *Shell) customWork(stage string, fn func(context.Context) (customsOutcome, error), done func(customsOutcome, error)) {
	a := &s.customs
	if s.closed || a.running || !s.customsActive.CompareAndSwap(false, true) {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.ctx = ctx
	a.cancel = cancel
	a.job++
	id := a.job
	a.running, a.status = true, stage
	dispatch := s.d.Dispatch
	s.customsWorkers.Add(1)
	go func() {
		defer s.customsWorkers.Done()
		defer cancel()
		out, err := runCustomWork(ctx, fn)
		s.customsActive.Store(false)
		dispatch(func() {
			if s.closed || a.job != id {
				return
			}
			a.running = false
			done(out, err)
		})
	}()
}
func runCustomWork(ctx context.Context, fn func(context.Context) (customsOutcome, error)) (out customsOutcome, err error) {
	defer func() {
		if recover() != nil {
			out = customsOutcome{}
			err = errors.New("报关单处理异常，任务已停止，请核对当前项")
		}
	}()
	return fn(ctx)
}
func (s *Shell) WaitCustoms() { s.customsWorkers.Wait() }
func (s *Shell) PauseCustoms() {
	a := &s.customs
	if a.session && a.control != nil {
		a.control.Send(customs.Pause)
		a.paused = true
		a.status = "已暂停 · 恢复后继续当前项"
		s.updateCustomFloat()
	}
}
func (s *Shell) stopCustoms() {
	a := &s.customs
	if a.cancel != nil {
		a.cancel()
	}
	a.paused = false
	a.status = "正在停止…"
	if a.control != nil {
		a.control.Send(customs.Resume)
	}
	if s.d.Customs != nil && s.d.Customs.End != nil {
		s.d.Customs.End()
	}
}
func (s *Shell) invalidateCustoms() {
	a := &s.customs
	if a.running {
		return
	}
	a.data, a.snapshot = nil, nil
	a.index = nil
	a.current = -1
	a.allowValid = false
	a.status = "参数已更改，请重新读取清单"
}
func (s *Shell) reconfigureCustoms() {
	a := &s.customs
	if a.running || a.snapshot == nil {
		return
	}
	o, err := s.customOptions()
	if err != nil {
		a.status = err.Error()
		return
	}
	snapshot, err := customs.Reconfigure(*a.snapshot, o)
	if err != nil {
		a.status = err.Error()
		return
	}
	a.snapshot = &snapshot
	s.filterCustoms()
	a.status = "执行设置已变更，请核对编号清单后开始"
}
func (s *Shell) customOptions() (customs.Options, error) {
	a := &s.customs
	o := customs.DefaultOptions()
	o.URL, o.Directory, o.Keyboard, o.Dedupe, o.Strict, o.SkipExisting = a.url, a.directory, a.mode == 1, a.dedupe, a.strict, a.skipExisting
	var err error
	o.IntervalMS, err = strconv.Atoi(a.interval)
	if err != nil {
		return o, errors.New("发起间隔应为整数毫秒")
	}
	o.TimeoutMS, err = strconv.Atoi(a.timeout)
	if err != nil {
		return o, errors.New("等待上限应为整数毫秒")
	}
	return o, o.Validate()
}
func (s *Shell) loadCustoms() {
	a := &s.customs
	if a.running {
		return
	}
	skip, err := strconv.Atoi(a.skip)
	if err != nil {
		a.status = "跳过行数应为整数"
		return
	}
	o, err := s.customOptions()
	if err != nil {
		a.status = err.Error()
		return
	}
	file, readOptions := a.file, tabular.Options{Sheet: a.sheet, Column: a.column, Skip: skip, Encoding: a.encoding}
	a.snapshot, a.data = nil, nil
	a.index = nil
	a.allowValid = false
	s.customWork("正在读取与校验编号清单…", func(ctx context.Context) (customsOutcome, error) {
		d, err := tabular.Read(ctx, file, readOptions)
		if err != nil {
			return customsOutcome{}, err
		}
		p, err := customs.Build(d, o)
		if err != nil {
			return customsOutcome{}, err
		}
		d.Cells = nil
		snapshot := customs.NewSnapshot(p)
		return customsOutcome{data: &d, snapshot: &snapshot}, nil
	}, func(out customsOutcome, err error) {
		if err != nil {
			a.status = err.Error()
			return
		}
		a.data, a.snapshot = out.data, out.snapshot
		a.sheet = out.data.Sheet
		a.current = -1
		a.table = ui.ListState{}
		s.filterCustoms()
		p := a.snapshot.Plan
		a.status = fmt.Sprintf("校验就绪 · 有效 %d · 重复 %d · 异常 %d · 空行 %d", len(p.Items), p.Duplicates, len(p.Rejected), p.Empty)
	})
}
func (s *Shell) filterCustoms() {
	a := &s.customs
	a.index = nil
	a.selected = -1
	if a.snapshot == nil {
		return
	}
	for i, r := range a.snapshot.Records {
		if a.filter == 1 && r.State != customs.Verified && r.State != customs.Existing {
			continue
		}
		if a.filter == 2 && r.State != customs.NeedsReview && r.State != customs.Failed {
			continue
		}
		if !strings.Contains(strings.ToLower(r.ID+" "+string(r.State)+" "+r.Note), strings.ToLower(a.query)) {
			continue
		}
		a.index = append(a.index, i)
	}
}

func (s *Shell) pickCustoms(kind string) {
	a := &s.customs
	if a.running || s.d.Customs == nil || s.d.Customs.Pick == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.job++
	id := a.job
	a.running = true
	s.d.Customs.Pick(ctx, kind, func(path string, err error) {
		cancel()
		if s.closed || a.job != id {
			return
		}
		a.running = false
		if err != nil {
			a.status = "选择失败：" + err.Error()
			return
		}
		if path == "" {
			return
		}
		switch kind {
		case "table":
			a.file, a.sheet = path, ""
			s.loadCustoms()
		case "directory":
			a.directory = path
			s.reconfigureCustoms()
		case "snapshot":
			s.importCustoms(path)
		case "pdf":
			s.verifyCustomFile(path)
		}
	})
}
func (s *Shell) importCustoms(path string) {
	a := &s.customs
	s.customWork("正在校验恢复快照…", func(ctx context.Context) (customsOutcome, error) {
		snapshot, err := customs.ReadSnapshot(ctx, path)
		return customsOutcome{snapshot: &snapshot}, err
	}, func(out customsOutcome, err error) {
		if err != nil {
			a.status = err.Error()
			return
		}
		a.snapshot = out.snapshot
		a.data = nil
		a.current = -1
		a.file = out.snapshot.Plan.Source
		a.sheet = out.snapshot.Plan.Sheet
		if out.snapshot.Plan.Column != "" {
			a.column = out.snapshot.Plan.Column
		}
		a.skip = strconv.Itoa(out.snapshot.Plan.Skip)
		o := out.snapshot.Plan.Options
		a.directory, a.url = o.Directory, o.URL
		a.mode = 0
		if o.Keyboard {
			a.mode = 1
		}
		a.interval, a.timeout = strconv.Itoa(o.IntervalMS), strconv.Itoa(o.TimeoutMS)
		a.dedupe, a.strict, a.skipExisting = o.Dedupe, o.Strict, o.SkipExisting
		a.allowValid = false
		s.filterCustoms()
		a.status = "已导入恢复快照 · 重新选择浏览器后开始，下载记录需复核"
	})
}
func (s *Shell) saveCustoms(kind string) {
	a := &s.customs
	if a.running || s.d.Customs == nil || s.d.Customs.Save == nil {
		return
	}
	var snapshot customs.Snapshot
	if a.snapshot != nil {
		snapshot = a.snapshot.Clone()
	} else if kind != "template" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.running = true
	a.job++
	id := a.job
	s.d.Customs.Save(ctx, kind, snapshot, func(path string, err error) {
		cancel()
		if s.closed || a.job != id {
			return
		}
		a.running = false
		if err != nil {
			a.status = "保存失败：" + err.Error()
		} else if path == "" {
			a.status = "已取消保存"
		} else {
			a.lastExport = path
			a.status = "已保存到所选位置"
		}
	})
}
func (s *Shell) listCustomBrowsers() {
	a := &s.customs
	s.customWork("正在读取可用浏览器窗口…", func(ctx context.Context) (customsOutcome, error) {
		targets, err := browserassist.List(ctx)
		return customsOutcome{targets: targets}, err
	}, func(out customsOutcome, err error) {
		if err != nil {
			a.status = err.Error()
			return
		}
		a.targets = out.targets
		a.browser = -1
		a.browserOpen = true
		a.status = "请选择已登录且 UKey 就绪的浏览器窗口"
	})
}

func (s *Shell) startCustoms() {
	a := &s.customs
	if a.running || s.customsActive.Load() || a.snapshot == nil || len(a.snapshot.Records) == 0 {
		return
	}
	currentOptions, err := s.customOptions()
	if err != nil {
		a.status = err.Error()
		return
	}
	if currentOptions != a.snapshot.Plan.Options {
		a.status = "执行设置尚未应用，请核对设置后重新读取"
		return
	}
	if len(a.snapshot.Plan.Rejected) > 0 && !a.allowValid {
		a.status = "清单有异常项，请检查或明确选择仅处理有效项"
		return
	}
	snapshot := a.snapshot.Clone()
	engine := customs.Engine{}
	if snapshot.Plan.Options.Keyboard {
		if a.browser < 0 || a.browser >= len(a.targets) {
			a.status = "请在高级设置中选择准确的浏览器窗口"
			return
		}
		engine.Browser = browserassist.Driver{Target: a.targets[a.browser]}
	}
	if s.d.Customs == nil {
		a.status = "原生集成不可用"
		return
	}
	a.control = customs.NewControl()
	a.session = true
	a.paused = false
	a.current = -1
	if s.d.Customs.Begin != nil {
		if err := s.d.Customs.Begin(snapshot.Plan.Options.Keyboard, s.customFloat(), s.customCommand); err != nil {
			a.session = false
			a.status = err.Error()
			return
		}
	}
	control, dispatch := a.control, s.d.Dispatch
	// One pending UI callback batches records; workers never touch mutable UI state.
	var mu sync.Mutex
	var pending bool
	var updates []customs.Progress
	id := a.job + 1
	emit := func(p customs.Progress) {
		mu.Lock()
		updates = append(updates, p)
		if pending {
			mu.Unlock()
			return
		}
		pending = true
		mu.Unlock()
		dispatch(func() {
			mu.Lock()
			batch := updates
			updates = nil
			pending = false
			mu.Unlock()
			if s.closed || a.job != id || !a.session {
				return
			}
			for _, v := range batch {
				a.current, a.status, a.paused = v.Index, v.Status, v.Paused
				if v.Record != nil && v.Index < len(a.snapshot.Records) {
					a.snapshot.Records[v.Index] = *v.Record
				}
				if v.Started != "" {
					a.snapshot.Started = v.Started
				}
			}
			if a.filter != 0 || a.query != "" {
				s.filterCustoms()
			}
			s.updateCustomFloat()
		})
	}
	s.customWork("正在启动处理…", func(ctx context.Context) (customsOutcome, error) {
		out, err := engine.Run(ctx, snapshot, control, emit)
		return customsOutcome{snapshot: &out}, err
	}, func(out customsOutcome, err error) {
		a.session, a.paused = false, false
		if out.snapshot != nil {
			a.snapshot = out.snapshot
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				a.status = "已停止 · 已处理结果保留"
			} else {
				a.status = err.Error()
			}
		} else {
			a.status = "任务已结束 · 可导出报告或任务快照"
		}
		s.filterCustoms()
		if s.d.Customs.End != nil {
			s.d.Customs.End()
		}
	})
}
func (s *Shell) customCommand(action string) {
	a := &s.customs
	if s.closed {
		return
	}
	if action == "stop" {
		s.stopCustoms()
		return
	}
	if !a.session || a.control == nil {
		return
	}
	if action == string(customs.Pause) {
		s.PauseCustoms()
		return
	}
	if action == string(customs.Resume) {
		a.control.Send(customs.Resume)
		a.paused = false
		a.status = "正在继续当前项…"
		s.updateCustomFloat()
		return
	}
	if action == string(customs.Retry) {
		a.control.SendAt(a.current, customs.Retry)
		a.control.Send(customs.Resume)
		a.paused = false
		return
	}
	a.control.SendAt(a.current, customs.Command(action))
}

func (s *Shell) CustomsKeyboardActive() bool {
	return s.customs.session && s.customs.snapshot != nil && s.customs.snapshot.Plan.Options.Keyboard
}
func (s *Shell) associateCustoms() {
	a := &s.customs
	if !a.session {
		s.pickCustoms("pdf")
		return
	}
	if a.linkBusy || a.current < 0 || a.snapshot == nil || a.current >= len(a.snapshot.Records) || s.d.Customs == nil || s.d.Customs.Associate == nil {
		return
	}
	s.PauseCustoms()
	a.linkBusy = true
	id, index := a.job, a.current
	s.d.Customs.Associate(a.ctx, func(v pdfcheck.Evidence, err error) {
		if s.closed || a.job != id {
			return
		}
		a.linkBusy = false
		if err != nil {
			a.status = "文件核验失败：" + err.Error()
			return
		}
		if v.Path == "" {
			a.status = "已取消文件关联，任务保持暂停"
			return
		}
		if a.control.AssociateAt(index, v) {
			a.status = "PDF 已核验，正在关联当前项"
		}
	})
}
func (s *Shell) verifyCustomFile(path string) {
	a := &s.customs
	if a.snapshot == nil {
		return
	}
	index := a.current
	if a.selected >= 0 && a.selected < len(a.index) {
		index = a.index[a.selected]
	}
	if index < 0 || index >= len(a.snapshot.Records) {
		if a.selected < 0 || a.selected >= len(a.index) {
			a.status = "请先选中要关联的编号"
			return
		}
		index = a.index[a.selected]
	}
	s.customWork("正在核验所选 PDF…", func(ctx context.Context) (customsOutcome, error) {
		v, err := pdfcheck.Verify(ctx, filepath.Dir(path), filepath.Base(path))
		return customsOutcome{evidence: v}, err
	}, func(out customsOutcome, err error) {
		if err != nil {
			a.status = err.Error()
			return
		}
		r := &a.snapshot.Records[index]
		r.State, r.File, r.Bytes, r.Note = customs.Verified, out.evidence.Path, out.evidence.Bytes, "用户关联并通过只读 PDF 结构核验"
		r.At = time.Now().Format(time.RFC3339)
		a.status = "PDF 已关联并核验"
		s.filterCustoms()
	})
}

type CustomsFloat struct {
	ID, Status, Theme                                              string
	Index, Total, Completed, Verified, Existing, Confirmed, Review int
	Paused                                                         bool
}

func (s *Shell) customFloat() CustomsFloat {
	a := &s.customs
	v := CustomsFloat{Status: a.status, Theme: s.prefs.Theme, Index: a.current, Paused: a.paused}
	if a.snapshot == nil {
		return v
	}
	v.Total = len(a.snapshot.Records)
	if a.current >= 0 && a.current < v.Total {
		v.ID = a.snapshot.Records[a.current].ID
	}
	for _, r := range a.snapshot.Records {
		if r.State.Terminal() {
			v.Completed++
		}
		switch r.State {
		case customs.Verified:
			v.Verified++
		case customs.Existing:
			v.Existing++
		case customs.Confirmed:
			v.Confirmed++
		case customs.NeedsReview, customs.Failed:
			v.Review++
		}
	}
	return v
}
func (s *Shell) updateCustomFloat() {
	if s.d.Customs != nil && s.d.Customs.Update != nil {
		s.d.Customs.Update(s.customFloat())
	}
}
func (s *Shell) openCustomURL() {
	a := &s.customs
	if a.snapshot == nil || a.current < 0 || a.current >= len(a.snapshot.Records) || s.d.Customs == nil || s.d.Customs.OpenURL == nil {
		return
	}
	if err := s.d.Customs.OpenURL(a.snapshot.Plan.URL(a.current)); err != nil {
		a.status = "浏览器链接打开失败"
	}
}
func (s *Shell) retryCustoms() {
	a := &s.customs
	if a.running || a.snapshot == nil {
		return
	}
	copySnapshot := a.snapshot.Clone()
	for i := range copySnapshot.Records {
		r := &copySnapshot.Records[i]
		if !r.State.Terminal() {
			r.State = customs.Pending
		}
	}
	a.snapshot = &copySnapshot
	s.startCustoms()
}
func customSummary(v CustomsFloat) string {
	return fmt.Sprintf("已下载 %d · 已存在 %d · 人工确认 %d · 待确认 %d", v.Verified, v.Existing, v.Confirmed, v.Review)
}
