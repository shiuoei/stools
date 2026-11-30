package customs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/shiuoei/stools/internal/pdfcheck"
)

type Browser interface {
	Prepare(context.Context) error
	Navigate(context.Context, string) error
	Ready() bool
}
type Verifier func(context.Context, string, string) (pdfcheck.Evidence, error)
type Command string

const (
	Pause     Command = "pause"
	Resume    Command = "resume"
	Confirm   Command = "confirm"
	Skip      Command = "skip"
	Retry     Command = "retry"
	Check     Command = "check"
	Associate Command = "associate"
)

type Progress struct {
	Index        int
	Status       string
	Paused, Done bool
	Record       *Record
	Started      string
}
type itemCommand struct {
	Index    int
	Action   Command
	Evidence *pdfcheck.Evidence
}
type Control struct {
	mu        sync.Mutex
	paused    bool
	wake      chan struct{}
	commands  chan itemCommand
	navCancel context.CancelFunc
}

func NewControl() *Control {
	return &Control{wake: make(chan struct{}, 1), commands: make(chan itemCommand, 8)}
}
func (c *Control) Send(v Command) bool { return c.SendAt(-1, v) }
func (c *Control) SendAt(index int, v Command) bool {
	if v == Pause || v == Resume {
		c.mu.Lock()
		c.paused = v == Pause
		cancel := c.navCancel
		c.mu.Unlock()
		if v == Pause && cancel != nil {
			cancel()
		}
		select {
		case c.wake <- struct{}{}:
		default:
		}
		return true
	}
	select {
	case c.commands <- itemCommand{Index: index, Action: v}:
		return true
	default:
		return false
	}
}
func (c *Control) navigation(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	c.navCancel = cancel
	if c.paused {
		cancel()
	}
	c.mu.Unlock()
	return ctx, func() { c.mu.Lock(); c.navCancel = nil; c.mu.Unlock(); cancel() }
}
func (c *Control) AssociateAt(index int, e pdfcheck.Evidence) bool {
	select {
	case c.commands <- itemCommand{Index: index, Action: Associate, Evidence: &e}:
		return true
	default:
		return false
	}
}
func (c *Control) Paused() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.paused }
func (c *Control) gate(ctx context.Context) error {
	for c.Paused() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.wake:
		}
	}
	return ctx.Err()
}

type Engine struct {
	Browser         Browser
	Verify          Verifier
	Poll, Countdown time.Duration
}

func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func (e Engine) Run(ctx context.Context, s Snapshot, c *Control, emit func(Progress)) (out Snapshot, runErr error) {
	if err := ctx.Err(); err != nil {
		return s, err
	}
	if err := s.Validate(); err != nil {
		return s, err
	}
	out = s.Clone()
	if err := ValidateDirectory(out.Plan.Options.Directory); err != nil {
		return out, err
	}
	if out.Started == "" {
		out.Started = time.Now().Format(time.RFC3339)
	}
	activeIndex := -1
	var began time.Time
	finishTiming := func() {
		if activeIndex >= 0 {
			out.Records[activeIndex].ElapsedMS += time.Since(began).Milliseconds()
			activeIndex = -1
		}
	}
	defer finishTiming()
	defer func() {
		if ctx.Err() != nil {
			for i := range out.Records {
				r := &out.Records[i]
				if r.State == Waiting || r.State == Submitted {
					r.State = NeedsReview
					r.Note = "任务已停止，请复核本地文件后继续"
					r.At = time.Now().Format(time.RFC3339)
				}
			}
		}
	}()
	verify := e.Verify
	if verify == nil {
		verify = pdfcheck.Verify
	}
	poll := e.Poll
	if poll <= 0 {
		poll = 500 * time.Millisecond
	}
	keyboard := out.Plan.Options.Keyboard
	publish := func(i int, status string, r *Record) {
		if emit == nil {
			return
		}
		var copyRecord *Record
		if r != nil {
			v := *r
			copyRecord = &v
		}
		emit(Progress{Index: i, Status: status, Paused: c.Paused(), Record: copyRecord, Started: out.Started})
	}
	prepare := func(i int) error {
		if err := c.gate(ctx); err != nil {
			return err
		}
		if e.Browser == nil {
			return errors.New("当前平台浏览器辅助不可用")
		}
		publish(i, "准备目标浏览器…", nil)
		if err := e.Browser.Prepare(ctx); err != nil {
			return err
		}
		delay := e.Countdown
		if delay == 0 {
			delay = 3 * time.Second
		}
		for delay > 0 {
			if err := c.gate(ctx); err != nil {
				return err
			}
			step := min(delay, 100*time.Millisecond)
			if err := wait(ctx, step); err != nil {
				return err
			}
			delay -= step
		}
		if !e.Browser.Ready() {
			return errors.New("目标浏览器未在前台，请切回目标后继续")
		}
		return ctx.Err()
	}
	apply := func(index int, r *Record, cmd itemCommand) bool {
		if cmd.Index != index {
			return false
		}
		switch cmd.Action {
		case Confirm:
			r.State, r.Note = Confirmed, "用户确认处理，未计为已核验下载"
		case Skip:
			r.State, r.Note = Skipped, "用户跳过"
		case Associate:
			if cmd.Evidence != nil {
				r.State, r.File, r.Bytes, r.Note = Verified, cmd.Evidence.Path, cmd.Evidence.Bytes, "用户关联的 PDF 通过只读结构核验"
			}
		case Check:
			if evidence, err := verify(ctx, out.Plan.Options.Directory, r.ID+".pdf"); err == nil {
				r.State, r.File, r.Bytes, r.Note = Verified, evidence.Path, evidence.Bytes, "本地 PDF 结构核验通过"
			} else {
				r.Note = err.Error()
				publish(index, r.Note, r)
			}
		case Retry:
			return true
		}
		return false
	}
	decision := func(index int, r *Record) error {
		c.Send(Pause)
		publish(index, r.Note, r)
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case cmd := <-c.commands:
				if apply(index, r, cmd) || r.State.Terminal() {
					return nil
				}
			case <-c.wake:
				if !c.Paused() {
					return nil
				}
			}
		}
	}
	trialChecked := false
	for index := range out.Records {
		r := &out.Records[index]
		if r.State.Terminal() {
			continue
		}
		if err := c.gate(ctx); err != nil {
			return out, err
		}
		activeIndex, began = index, time.Now()
		for !r.State.Terminal() {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			if out.Plan.Options.SkipExisting {
				if v, err := verify(ctx, out.Plan.Options.Directory, r.ID+".pdf"); err == nil {
					r.State, r.File, r.Bytes, r.Note = Existing, v.Path, v.Bytes, "已存在的本地 PDF 通过结构核验"
					break
				}
			}
			baseline, err := candidates(ctx, out.Plan.Options.Directory, r.ID)
			if err != nil {
				return out, errors.New("下载目录无法读取或文件数量超限")
			}
			if keyboard {
				if err := prepare(index); err != nil {
					r.State, r.Note = NeedsReview, err.Error()
					publish(index, r.Note, r)
					if err = decision(index, r); err != nil {
						return out, err
					}
					continue
				}
				if err := c.gate(ctx); err != nil {
					return out, err
				}
				select {
				case cmd := <-c.commands:
					apply(index, r, cmd)
				default:
				}
				if r.State.Terminal() {
					break
				}
				r.Attempts++
				navigationCtx, endNavigation := c.navigation(ctx)
				navigationErr := e.Browser.Navigate(navigationCtx, out.Plan.URL(index))
				endNavigation()
				if navigationErr != nil {
					err := navigationErr
					if ctx.Err() == nil && c.Paused() {
						err = errors.New("已暂停输入，请复核当前项后继续")
					}
					r.State, r.Note = NeedsReview, err.Error()
					publish(index, r.Note, r)
					if err = decision(index, r); err != nil {
						return out, err
					}
					continue
				}
				r.State, r.Note = Waiting, "链接已提交，等待本地 PDF"
			} else {
				r.Attempts++
				r.State, r.Note = Waiting, "打开或复制链接后处理；可核验文件、确认或跳过"
			}
			publish(index, r.Note, r)
			ticker := time.NewTicker(poll)
			deadline := time.Now().Add(time.Duration(out.Plan.Options.TimeoutMS) * time.Millisecond)
			var previous map[string]stamp
			retryItem, wasPaused := false, false
			for !r.State.Terminal() && !retryItem {
				if c.Paused() && !wasPaused {
					publish(index, "已暂停 · 不发起下一编号", nil)
					wasPaused = true
				}
				select {
				case <-ctx.Done():
					ticker.Stop()
					return out, ctx.Err()
				case cmd := <-c.commands:
					retryItem = apply(index, r, cmd)
				case <-c.wake:
					if wasPaused && !c.Paused() {
						wasPaused = false
						deadline = time.Now().Add(time.Duration(out.Plan.Options.TimeoutMS) * time.Millisecond)
						if keyboard {
							if err := prepare(index); err != nil {
								c.Send(Pause)
								publish(index, err.Error(), nil)
							}
						}
						publish(index, "已继续，等待本地 PDF", nil)
					}
				case <-ticker.C:
					if !keyboard {
						continue
					}
					if !c.Paused() && !e.Browser.Ready() {
						c.Send(Pause)
						wasPaused = true
						publish(index, "浏览器离开前台，已暂停；处理后点击继续", nil)
					}
					current, err := candidates(ctx, out.Plan.Options.Directory, r.ID)
					if err != nil {
						r.Note = "无法读取下载目录，请检查设置"
					} else {
						var eligible []string
						for name, now := range current {
							old, existed := baseline[name]
							last, stable := previous[name]
							if (!existed || !now.equal(old)) && stable && now.equal(last) {
								eligible = append(eligible, name)
							}
						}
						if len(eligible) == 1 {
							if v, err := verify(ctx, out.Plan.Options.Directory, eligible[0]); err == nil {
								r.State, r.File, r.Bytes, r.Note = Verified, v.Path, v.Bytes, "匹配编号的 PDF 文件结构核验通过"
							} else if r.Note != err.Error() {
								r.Note = err.Error()
								publish(index, "文件尚未通过核验："+r.Note, r)
							}
						} else if len(eligible) > 1 {
							r.Note = "有多个候选 PDF，请手动关联"
						}
						previous = current
					}
					if !r.State.Terminal() && !c.Paused() && time.Now().After(deadline) {
						r.State, r.Note = NeedsReview, "下载等待超时，请检查登录、UKey 或浏览器保存行为"
						c.Send(Pause)
						wasPaused = true
						publish(index, r.Note, r)
					}
				}
			}
			ticker.Stop()
		}
		finishTiming()
		r.At = time.Now().Format(time.RFC3339)
		publish(index, "本项处理已记录", r)
		if keyboard && r.State == Verified && !trialChecked && index+1 < len(out.Records) {
			trialChecked = true
			c.Send(Pause)
			publish(index, "首条 PDF 已核验，确认后继续整批", nil)
		}
		if keyboard && index+1 < len(out.Records) {
			if err := wait(ctx, time.Duration(out.Plan.Options.IntervalMS)*time.Millisecond); err != nil {
				return out, err
			}
		}
	}
	if emit != nil {
		emit(Progress{Index: len(out.Records), Status: "任务已完成", Done: true, Started: out.Started})
	}
	return out, nil
}

type stamp struct {
	size     int64
	modified time.Time
	info     os.FileInfo
}

func (a stamp) equal(b stamp) bool {
	return a.size == b.size && a.modified.Equal(b.modified) && os.SameFile(a.info, b.info)
}
func candidates(ctx context.Context, dir, id string) (map[string]stamp, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := make(map[string]stamp)
	pattern := regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(id) + `(?: \([0-9]+\))?\.pdf$`)
	for count := 0; ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := f.ReadDir(256)
		if err != nil && err != io.EOF {
			return nil, err
		}
		for _, entry := range entries {
			count++
			if count > 100000 {
				return nil, errors.New("下载目录文件过多，请使用较小目录")
			}
			if !pattern.MatchString(entry.Name()) {
				continue
			}
			st, err := entry.Info()
			if err == nil && st.Mode().IsRegular() {
				out[entry.Name()] = stamp{size: st.Size(), modified: st.ModTime(), info: st}
			}
		}
		if len(entries) == 0 {
			break
		}
	}
	return out, nil
}
func ValidateDirectory(dir string) error {
	if dir == "" {
		return errors.New("请选择浏览器实际下载目录")
	}
	st, err := os.Stat(filepath.Clean(dir))
	if err != nil || !st.IsDir() {
		return errors.New("下载目录不存在或无法访问")
	}
	return nil
}
