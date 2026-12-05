package app

import (
	"context"
	"errors"
	"sync"

	"github.com/egoist/mygo"
	"github.com/shiuoei/stools/internal/desktop"
)

type startupController struct {
	main    *mygo.Window
	workers sync.WaitGroup
}

func (b *startupController) actions() *desktop.StartupActions {
	if !mygo.App.IsPackaged() {
		return &desktop.StartupActions{Unavailable: "开发版不注册开机自启，请在打包版中设置"}
	}
	return &desktop.StartupActions{
		Read: func(ctx context.Context, done func(bool, error)) { b.work(ctx, nil, done) },
		Set: func(ctx context.Context, enabled bool, done func(bool, error)) {
			b.work(ctx, &enabled, done)
		},
	}
}

func (b *startupController) work(ctx context.Context, requested *bool, done func(bool, error)) {
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		var enabled bool
		var err error
		// MyGo's login APIs require the native main thread. Check cancellation
		// there too, so a queued change cannot register after the window closes.
		mygo.RunOnMain(func() {
			if ctx.Err() != nil {
				return
			}
			if requested != nil {
				err = mygo.App.SetOpenAtLogin(*requested)
			}
			enabled = mygo.App.OpenAtLogin()
			if requested != nil && err == nil && enabled != *requested {
				err = errors.New("startup state not applied")
			}
		})
		if ctx.Err() != nil {
			return
		}
		b.main.Update(func() {
			if ctx.Err() == nil {
				done(enabled, err)
			}
		})
	}()
}
