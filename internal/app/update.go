package app

import (
	"bytes"
	"image"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/shiuoei/stools/internal/desktop"
	"golang.org/x/image/draw"
)

func nativeUpdaterOptions() updater.Options {
	// The current interface is Simplified Chinese. Pin this language at launch
	// so the updater follows the app, independently of the OS locale.
	return updater.Options{Language: "zh-CN", Interval: 24 * time.Hour}
}

type updateController struct {
	main    *mygo.Window
	state   desktop.UpdateSnapshot
	tray    *mygo.Tray
	off     func()
	closed  bool // main thread
	workers sync.WaitGroup
}

func newUpdateController(main *mygo.Window, logger *slog.Logger) *updateController {
	b := &updateController{main: main}
	b.refresh()
	b.off = updater.OnChange(func() {
		if !b.closed {
			b.refresh()
			main.Invalidate()
		}
	})
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		logger.Warn("update_tray_unavailable")
		return b
	}
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		icon, err := updateTrayIcon(filepath.Join(resources, "icon.png"))
		main.Update(func() {
			if b.closed {
				return
			}
			if err != nil {
				logger.Warn("update_tray_unavailable")
				return
			}
			b.tray, err = mygo.NewTray(mygo.TrayOptions{
				ID: "main", ToolTip: "STools", Icon: icon,
				Menu: mygo.NewMenu([]*mygo.MenuItem{
					{Label: "打开 STools", Click: func(*mygo.MenuItem, *mygo.Window) {
						if !b.closed {
							main.Show()
							main.Focus()
						}
					}},
					{Label: "检查更新…", Click: func(*mygo.MenuItem, *mygo.Window) {
						if !b.closed {
							updater.CheckForUpdates()
						}
					}},
					{Label: "退出 STools", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
				}),
			})
			if err != nil {
				logger.Warn("update_tray_unavailable")
			}
		})
	}()
	return b
}

func (b *updateController) refresh() {
	b.state = desktop.UpdateSnapshot{Packaged: mygo.App.IsPackaged(), Enabled: mygo.Updater.Enabled(),
		AutomaticChecks: updater.AutomaticChecks(), LastCheck: updater.LastCheck(), AvailableVersion: updater.AvailableVersion()}
}

func (b *updateController) actions() *desktop.UpdateActions {
	return &desktop.UpdateActions{
		Check: func() {
			if !b.closed {
				updater.CheckForUpdates()
			}
		},
		Snapshot: func() desktop.UpdateSnapshot { return b.state },
		SetAutomaticChecks: func(enabled bool) {
			if !b.closed {
				updater.SetAutomaticChecks(enabled)
				b.refresh()
			}
		},
		OpenURL: mygo.Shell.OpenExternal,
	}
}

func (b *updateController) close() {
	if b.closed {
		return
	}
	b.closed = true
	if b.off != nil {
		b.off()
	}
	if b.tray != nil {
		b.tray.Destroy()
	}
}

func updateTrayIcon(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	source, err := png.Decode(f)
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
