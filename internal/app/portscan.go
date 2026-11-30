package app

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/shiuoei/stools/internal/desktop"
	"github.com/shiuoei/stools/internal/netstate"
	"github.com/shiuoei/stools/internal/tool/portscan"
)

type portController struct {
	main    *mygo.Window
	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup
	closed  bool // main thread
}

func newPortController(main *mygo.Window) *portController {
	ctx, cancel := context.WithCancel(context.Background())
	return &portController{main: main, ctx: ctx, cancel: cancel}
}
func (b *portController) close() { b.closed = true; b.cancel() }
func (b *portController) work(parent context.Context, fn func(context.Context)) {
	if b.closed {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(b.ctx, cancel)
	b.workers.Add(1)
	go func() { defer b.workers.Done(); defer cancel(); defer stop(); fn(ctx) }()
}
func (b *portController) actions() *desktop.PortActions {
	return &desktop.PortActions{Engine: portscan.Engine{}, Local: &netstate.Reader{}, LocalSupported: netstate.Supported(),
		Networks: func(ctx context.Context) ([]string, error) {
			addrs, err := net.InterfaceAddrs()
			if err != nil {
				return nil, err
			}
			var out []string
			for _, addr := range addrs {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				p, err := netip.ParsePrefix(addr.String())
				if err == nil && p.Addr().Is4() && !p.Addr().IsLoopback() {
					v := p.Masked().String()
					if !slices.Contains(out, v) {
						out = append(out, v)
					}
				}
			}
			slices.Sort(out)
			return out, nil
		},
		Export: func(ctx context.Context, result *portscan.Result, indices []int, csvFormat bool, done func(string, error)) {
			b.work(ctx, func(workerCtx context.Context) {
				ext, label := "txt", "文本报告"
				if csvFormat {
					ext, label = "csv", "CSV 报告"
				}
				name := "端口检测-" + time.Now().Format("20060102-150405.000") + "." + ext
				path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: b.main, Title: "导出当前筛选结果", DefaultPath: name, Filters: []mygo.FileFilter{{Name: label, Extensions: []string{ext}}}})
				if err == nil && path != "" && workerCtx.Err() == nil {
					if filepath.Ext(path) == "" {
						path += "." + ext
					}
					err = portscan.Export(workerCtx, path, result, indices, csvFormat)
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
	}
}
