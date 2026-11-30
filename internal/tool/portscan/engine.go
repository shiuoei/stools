package portscan

import (
	"context"
	"errors"
	"net"
	"sync"
	"syscall"
	"time"
)

type State uint8

const (
	Unstarted State = iota
	Open
	Refused
	TimedOut
	Unreachable
	Failed
	Cancelled
)

func (s State) String() string {
	switch s {
	case Open:
		return "开放"
	case Refused:
		return "拒绝"
	case TimedOut:
		return "超时"
	case Unreachable:
		return "不可达"
	case Failed:
		return "检测错误"
	case Cancelled:
		return "已取消"
	default:
		return "未检测"
	}
}

// Outcome is compact: the endpoint is recovered from its plan index.
type Outcome struct {
	Micros uint32
	State  State
}
type Change struct {
	Index   int
	Outcome Outcome
}
type Stats struct {
	Total, Started, Completed int
	Counts                    [7]int
}

func (s Stats) Inflight() int { return s.Started - s.Completed }

type Update struct {
	Stats   Stats
	Changes []Change
}
type Result struct {
	Plan           *Plan
	Outcomes       []Outcome
	Stats          Stats
	Started, Ended time.Time
	Err            error
}
type Dialer interface {
	DialContext(context.Context, string, string) (net.Conn, error)
}
type Engine struct{ Dialer Dialer }

func attempt(ctx context.Context, dial Dialer, address string, timeout time.Duration) (out Outcome, fatal bool) {
	defer func() {
		if recover() != nil {
			out = Outcome{State: Failed}
			fatal = true
		}
	}()
	probe, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	conn, err := dial.DialContext(probe, "tcp4", address)
	if conn != nil {
		defer conn.Close()
	}
	elapsed := time.Since(start).Microseconds()
	if elapsed > int64(^uint32(0)) {
		elapsed = int64(^uint32(0))
	}
	return Outcome{State: classify(probe, err), Micros: uint32(elapsed)}, resourceError(err)
}

func classify(ctx context.Context, err error) State {
	if err == nil {
		return Open
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return Cancelled
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return TimedOut
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return Refused
	}
	if errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return Unreachable
	}
	return classifyPlatform(err)
}

// Run owns all mutable outcomes. Each progress batch transfers its own slice.
// Cancellation drains already started attempts and emits their terminal states.
func (e Engine) Run(parent context.Context, p *Plan, publish func(Update)) (r *Result) {
	r = &Result{Plan: p, Started: time.Now(), Outcomes: make([]Outcome, p.Count()), Stats: Stats{Total: p.Count()}}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	dial := e.Dialer
	if dial == nil {
		dial = &net.Dialer{}
	}
	type event struct {
		index int
		start bool
		out   Outcome
		fatal bool
	}
	events := make(chan event, p.options.Concurrency*2)
	jobs := make(chan int)
	var wg sync.WaitGroup
	workers := min(p.options.Concurrency, p.Count())
	wg.Add(workers + 1)
	go func() {
		defer wg.Done()
		defer close(jobs)
		interval := time.Second / time.Duration(p.options.Rate)
		timer := time.NewTimer(0)
		defer timer.Stop()
		for i := 0; i < p.Count(); i++ {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			select {
			case <-ctx.Done():
				return
			case jobs <- i:
			}
			timer.Reset(interval)
		}
	}()
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					continue
				}
				events <- event{index: i, start: true}
				out, fatal := attempt(ctx, dial, p.Endpoint(i).String(), p.options.Timeout)
				events <- event{index: i, out: out, fatal: fatal}
			}
		}()
	}
	go func() { wg.Wait(); close(events) }()
	defer func() {
		cancel()
		for range events {
		}
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var changes []Change
	flush := func() {
		if publish != nil {
			publish(Update{Stats: r.Stats, Changes: changes})
		}
		changes = nil
	}
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				if r.Err == nil {
					r.Err = parent.Err()
				}
				r.Ended = time.Now()
				flush()
				return r
			}
			if ev.start {
				r.Stats.Started++
				continue
			}
			r.Outcomes[ev.index] = ev.out
			r.Stats.Completed++
			r.Stats.Counts[ev.out.State]++
			changes = append(changes, Change{Index: ev.index, Outcome: ev.out})
			if ev.fatal && r.Err == nil {
				r.Err = errors.New("本机检测异常或网络资源不足，已停止继续检测")
				cancel()
			}
		case <-ticker.C:
			flush()
		}
	}
}
