// Package task runs one cancellable tool operation at a time.
package task

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/shiuoei/stools/internal/tool"
)

var (
	ErrBusy   = errors.New("已有任务正在运行")
	ErrClosed = errors.New("任务执行器已关闭")
)

type Result struct {
	Output   string
	Err      error
	Duration time.Duration
}

// Runner owns worker cancellation. It never touches UI state.
// Tools must cooperate with cancellation; Go cannot kill a goroutine.
type Runner struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	closed bool
	wg     sync.WaitGroup
}

func (r *Runner) Start(parent context.Context, t tool.Tool, input string, timeout time.Duration) (<-chan Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrClosed
	}
	if r.cancel != nil {
		return nil, ErrBusy
	}
	if len(input) > tool.MaxInputBytes {
		return nil, fmt.Errorf("输入不能超过 1 MiB")
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	r.cancel = cancel
	ch := make(chan Result, 1)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		start := time.Now()
		out, err := execute(ctx, t, input)
		if ctx.Err() != nil {
			out, err = "", ctx.Err()
		}
		cancel()
		r.mu.Lock()
		r.cancel = nil
		r.mu.Unlock()
		ch <- Result{Output: out, Err: err, Duration: time.Since(start)}
		close(ch)
	}()
	return ch, nil
}

func execute(ctx context.Context, t tool.Tool, input string) (out string, err error) {
	defer func() {
		if recover() != nil {
			// Panic values can include user content; don't surface or log them.
			out, err = "", errors.New("工具执行异常，请检查该工具的实现")
		}
	}()
	return t.Run(ctx, input)
}

func (r *Runner) Cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		r.cancel()
	}
}

func (r *Runner) Close() {
	r.mu.Lock()
	r.closed = true
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
}

// Wait is for shutdown after the event loop stops, never an input callback.
func (r *Runner) Wait() { r.wg.Wait() }
