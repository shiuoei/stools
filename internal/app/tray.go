package app

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/shiuoei/stools/resources"
	"golang.org/x/image/draw"
)

// trayController is application-owned, independent of the updater. All fields
// other than workers are accessed only on the native main thread.
type trayController struct {
	life             *lifecycleController
	tray             *mygo.Tray
	menu             *mygo.Menu
	closed, notified bool
	workers          sync.WaitGroup
	ctx              context.Context
	cancel           context.CancelFunc
}

func newTrayController(life *lifecycleController, logger *slog.Logger) *trayController {
	ctx, cancel := context.WithCancel(context.Background())
	b := &trayController{life: life, ctx: ctx, cancel: cancel}
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		icon, err := trayIcon(resources.Icon)
		life.main.Update(func() {
			if b.closed {
				return
			}
			if err == nil {
				b.tray, err = mygo.NewTray(mygo.TrayOptions{ID: "main", ToolTip: "STools", Icon: icon})
			}
			if err != nil {
				logger.Warn("tray_unavailable")
				b.unavailable()
				return
			}
			b.menu = mygo.NewMenu([]*mygo.MenuItem{
				{Label: "打开 STools", Click: b.action(life.showMain)},
				{ID: "capture", Label: "区域截图", Click: b.action(func() {
					if life.shell.CanTrayCapture() && life.records.selection == nil {
						life.shell.PauseCustoms()
						life.shell.StartCapture(0, "edit")
					}
				})},
				{ID: "record", Label: "屏幕录制…", Click: b.action(func() {
					if life.shell.CanTrayRecording() && life.records.selection == nil {
						life.showMain()
						life.shell.OpenRecording()
					}
				})},
				mygo.Separator(),
				{Label: "设置…", Click: b.action(func() { life.showMain(); life.shell.OpenSettings() })},
				{ID: "update", Label: "检查更新…", Click: b.action(updater.CheckForUpdates)},
				mygo.Separator(),
				{Label: "退出 STools", Click: b.action(life.requestQuit)},
			})
			if runtime.GOOS == "linux" {
				b.tray.SetMenu(b.menu)
			} else {
				b.tray.OnRightClick(func() {
					if b.closed {
						return
					}
					b.refresh()
					b.tray.SetMenu(b.menu)
					b.tray.PopUpMenu()
					if !b.closed {
						b.tray.SetMenu(nil)
					}
				})
			}
			b.tray.OnClick(func() {
				if !b.closed {
					life.showMain()
				}
			})
			b.refresh()
			b.verifyReady()
		})
	}()
	return b
}

func (b *trayController) action(fn func()) func(*mygo.MenuItem, *mygo.Window) {
	return func(*mygo.MenuItem, *mygo.Window) {
		if !b.closed && !b.life.visibility.quitting && !b.life.pendingQuit {
			fn()
		}
	}
}

func (b *trayController) available() bool {
	if b.closed || b.tray == nil {
		return false
	}
	// Bounds is a positive presence probe on Windows and macOS. Other hosts
	// may return no bounds; stay visible rather than assume they have a tray.
	r := b.tray.Bounds()
	return r.Width > 0 && r.Height > 0
}

func (b *trayController) verifyReady() {
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		// Native icon addition is asynchronous; bounded retries never keep an
		// unreachable login instance hidden indefinitely.
		for attempt := range 10 {
			select {
			case <-b.ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
			last := attempt == 9
			checked := make(chan bool, 1)
			b.life.main.Update(func() {
				if b.closed {
					checked <- true
					return
				}
				if b.available() {
					b.life.main.Invalidate()
					checked <- true
				} else {
					if last {
						b.unavailable()
					}
					checked <- last
				}
			})
			select {
			case <-b.ctx.Done():
				return
			case stop := <-checked:
				if stop {
					return
				}
			}
		}
	}()
}

func (b *trayController) unavailable() {
	b.life.showMain()
	b.life.shell.SetWindowNotice("托盘暂不可用，将保留主窗口；可在设置中退出应用。")
}

func (b *trayController) refresh() {
	if b.closed || b.tray == nil || b.menu == nil {
		return
	}
	active := b.life.records != nil && b.life.records.active
	b.menu.ItemByID("capture").SetEnabled(!b.life.pendingQuit && b.life.shell.CanTrayCapture() && b.life.records.selection == nil)
	label, tip := "屏幕录制…", "STools"
	if active {
		label, tip = "查看录制", "STools · 正在录制"
		if b.life.records.event.State == "paused" {
			tip = "STools · 已暂停"
		}
	}
	b.menu.ItemByID("record").SetLabel(label)
	b.menu.ItemByID("record").SetEnabled(!b.life.pendingQuit && b.life.shell.CanTrayRecording() && b.life.records.selection == nil)
	b.menu.ItemByID("update").SetEnabled(mygo.Updater.Enabled() && !b.life.pendingQuit)
	b.tray.SetToolTip(tip)
}

func (b *trayController) notifyHidden() {
	if b.notified || b.closed {
		return
	}
	b.notified = true
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		_ = mygo.NewNotification(mygo.NotificationOptions{Title: "STools", Body: "STools 已在托盘运行，右键图标可退出。", Silent: true}).ShowContext(b.ctx)
	}()
}

func (b *trayController) close() {
	if b.closed {
		return
	}
	b.closed = true
	b.cancel()
	if b.tray != nil {
		b.tray.Destroy()
	}
}

func trayIcon(data []byte) ([]byte, error) {
	source, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	icon := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	draw.CatmullRom.Scale(icon, icon.Bounds(), source, source.Bounds(), draw.Src, nil)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, icon); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}
