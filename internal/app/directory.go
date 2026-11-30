package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/shiuoei/stools/internal/desktop"
	"github.com/shiuoei/stools/internal/fileops"
	"github.com/shiuoei/stools/internal/tool/directory"
)

// RunRecycleHelper runs before normal application initialization. It does not
// acquire the app's single-instance lock, open windows or load user settings.
func RunRecycleHelper() error {
	var result error
	mygo.App.WhenReady(func() {
		result = fileops.ServeRecycle(os.Stdin, os.Stdout, mygo.Shell.TrashItem)
		mygo.App.Quit()
	})
	if err := mygo.App.Run(); err != nil {
		return err
	}
	return result
}

type directoryController struct {
	main    *mygo.Window
	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup
	closed  bool // main thread only
}

func newDirectoryController(main *mygo.Window) *directoryController {
	ctx, cancel := context.WithCancel(context.Background())
	return &directoryController{main: main, ctx: ctx, cancel: cancel}
}

func (b *directoryController) work(parent context.Context, fn func(context.Context)) {
	if b.closed {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(b.ctx, cancel)
	b.workers.Add(1)
	go func() { defer b.workers.Done(); defer stop(); defer cancel(); fn(ctx) }()
}

func (b *directoryController) close() { b.closed = true; b.cancel() }

func (b *directoryController) actions(dataDir, logDir string) *desktop.DirectoryActions {
	exe, _ := os.Executable()
	protected := []string{dataDir, logDir, filepath.Dir(exe)}
	for _, key := range []string{"WINDIR", "ProgramFiles", "ProgramFiles(x86)"} {
		if path := os.Getenv(key); path != "" {
			protected = append(protected, path)
		}
	}
	return &desktop.DirectoryActions{
		Protected: protected, CanRecycle: fileops.SupportsRecycle(),
		NewRecycler: func() (directory.Recycler, error) { return fileops.NewRecycler() },
		Pick: func(ctx context.Context, done func(string, error)) {
			b.work(ctx, func(workerCtx context.Context) {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: b.main, Title: "选择分组目录", Directory: true})
				path := ""
				if len(paths) > 0 {
					path = paths[0]
				}
				if workerCtx.Err() != nil {
					err = workerCtx.Err()
				}
				b.main.Update(func() {
					if !b.closed {
						done(path, err)
					}
				})
			})
		},
		Export: func(ctx context.Context, plan *directory.Plan, options directory.ExportOptions, done func(string, int, error)) {
			b.work(ctx, func(workerCtx context.Context) {
				name := "文件名清单-" + time.Now().Format("20060102-150405.000") + ".csv"
				path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: b.main, Title: "导出本次分组文件名清单", DefaultPath: filepath.Join(plan.Directory(), name), Filters: []mygo.FileFilter{{Name: "CSV 文件", Extensions: []string{"csv"}}}})
				count := 0
				if err == nil && path != "" && workerCtx.Err() == nil {
					if filepath.Ext(path) == "" {
						path += ".csv"
					}
					count, err = directory.Export(workerCtx, plan, path, options)
				}
				if workerCtx.Err() != nil {
					err = workerCtx.Err()
				}
				b.main.Update(func() {
					if !b.closed {
						done(path, count, err)
					}
				})
			})
		},
	}
}
