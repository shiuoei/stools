package app

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/desktop"
	"github.com/shiuoei/stools/internal/pdfcheck"
	"github.com/shiuoei/stools/internal/tabular"
	"github.com/shiuoei/stools/internal/tool/customs"
)

type customsController struct {
	lifecycle                 *lifecycleController
	restore                   func()
	main, float               *mygo.Window
	ctx                       context.Context
	cancel                    context.CancelFunc
	workers                   sync.WaitGroup
	closed, closing, shortcut bool
	view                      desktop.CustomsFloat
	command                   func(string)
}

func newCustomsController(main *mygo.Window) *customsController {
	ctx, cancel := context.WithCancel(context.Background())
	return &customsController{main: main, ctx: ctx, cancel: cancel}
}
func (b *customsController) work(parent context.Context, fn func(context.Context)) {
	if b.closed {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(b.ctx, cancel)
	b.workers.Add(1)
	go func() { defer b.workers.Done(); defer stop(); defer cancel(); fn(ctx) }()
}
func (b *customsController) end() {
	if b.shortcut {
		mygo.GlobalShortcut.Unregister("CmdOrCtrl+Alt+End")
		b.shortcut = false
	}
	if b.float != nil {
		b.closing = true
		b.float.Close()
		b.float = nil
		b.closing = false
	}
	b.command = nil
	if !b.closed && b.main != nil {
		if b.restore != nil {
			b.restore()
			b.restore = nil
		}
	}
}
func (b *customsController) close() {
	if b.closed {
		return
	}
	b.closed = true
	b.cancel()
	b.end()
}
func (b *customsController) begin(keyboard bool, v desktop.CustomsFloat, command func(string)) error {
	if b.closed {
		return errors.New("应用正在关闭")
	}
	b.end()
	b.view = v
	b.command = command
	floatCommand := func(action string) {
		if action == "show" {
			command(string(customs.Pause))
			b.lifecycle.showMain()
		} else {
			command(action)
		}
	}
	float := mygo.NewWindow(mygo.WindowOptions{Title: "报关单下载进度", Width: 360, Height: 210, Hidden: true, AlwaysOnTop: true, SkipTaskbar: true, DisableResize: true, Content: ui.View(desktop.CustomsFloatView(&b.view, floatCommand))})
	b.float = float
	if err := customsNoActivate(float.NativeHandle()); err != nil {
		b.end()
		return err
	}
	float.OnClose(func(e *mygo.CloseEvent) {
		if !b.closing && !b.closed {
			command(string(customs.Pause))
			b.lifecycle.showMain()
		}
	})
	float.OnClosed(func() {
		if b.float == float {
			b.float = nil
		}
	})
	if err := mygo.GlobalShortcut.Register("CmdOrCtrl+Alt+End", func() {
		if b.command != nil {
			b.command("stop")
		}
	}); err == nil {
		b.shortcut = true
	}
	float.ShowInactive()
	if keyboard {
		b.restore = b.lifecycle.hideForWorkflow()
	}
	return nil
}
func (b *customsController) actions() *desktop.CustomsActions {
	downloadDirectory, _ := mygo.App.Path(mygo.PathDownloads)
	return &desktop.CustomsActions{Downloads: downloadDirectory, OpenURL: mygo.Shell.OpenExternal, Begin: b.begin, End: b.end, Update: func(v desktop.CustomsFloat) {
		b.view = v
		if !b.shortcut {
			b.view.Status += " · 全局停止键不可用，请使用悬浮停止"
		}
		if b.float != nil {
			b.float.Invalidate()
		}
	},
		Associate: func(ctx context.Context, done func(pdfcheck.Evidence, error)) {
			b.work(ctx, func(ctx context.Context) {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: b.main, Title: "关联当前编号的 PDF 并只读核验", Filters: []mygo.FileFilter{{Name: "PDF", Extensions: []string{"pdf"}}}})
				var evidence pdfcheck.Evidence
				if err == nil && len(paths) > 0 && ctx.Err() == nil {
					evidence, err = pdfcheck.Verify(ctx, filepath.Dir(paths[0]), filepath.Base(paths[0]))
				}
				if ctx.Err() != nil {
					err = ctx.Err()
				}
				b.main.Update(func() {
					if !b.closed {
						done(evidence, err)
					}
				})
			})
		},
		Pick: func(ctx context.Context, kind string, done func(string, error)) {
			b.work(ctx, func(ctx context.Context) {
				title := "选择编号清单"
				opts := mygo.OpenDialogOptions{Parent: b.main, Title: title, Filters: []mygo.FileFilter{{Name: "编号清单", Extensions: []string{"xlsx", "csv"}}}}
				switch kind {
				case "directory":
					opts.Title = "选择浏览器实际下载目录"
					opts.Directory = true
					opts.Filters = nil
				case "snapshot":
					opts.Title = "导入任务快照"
					opts.Filters = []mygo.FileFilter{{Name: "任务快照", Extensions: []string{"json"}}}
				case "pdf":
					opts.Title = "关联并核验本地 PDF"
					opts.Filters = []mygo.FileFilter{{Name: "PDF", Extensions: []string{"pdf"}}}
				}
				paths, err := mygo.Dialog.Open(opts)
				path := ""
				if len(paths) > 0 {
					path = paths[0]
				}
				if ctx.Err() != nil {
					err = ctx.Err()
				}
				b.main.Update(func() {
					if !b.closed {
						done(path, err)
					}
				})
			})
		},
		Save: func(ctx context.Context, kind string, snapshot customs.Snapshot, done func(string, error)) {
			b.work(ctx, func(ctx context.Context) {
				ext, title := "csv", "导出报关单处理结果"
				if kind == "snapshot" {
					ext, title = "json", "导出任务快照（包含编号与结果）"
				}
				if kind == "template" {
					ext, title = "xlsx", "另存报关单编号模板"
				}
				name := "报关单-" + kind + "-" + time.Now().Format("20060102-150405.000") + "." + ext
				path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: b.main, Title: title, DefaultPath: name, Filters: []mygo.FileFilter{{Name: title, Extensions: []string{ext}}}})
				if err == nil && path != "" && ctx.Err() == nil {
					if filepath.Ext(path) == "" {
						path += "." + ext
					}
					if kind == "template" {
						err = tabular.ExportTemplate(ctx, path)
					} else {
						err = customs.Export(ctx, path, snapshot, kind == "snapshot")
					}
				}
				if ctx.Err() != nil {
					err = ctx.Err()
				}
				b.main.Update(func() {
					if !b.closed {
						done(path, err)
					}
				})
			})
		},
	}
}
