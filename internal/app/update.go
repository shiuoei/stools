package app

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/shiuoei/stools/internal/desktop"
)

func nativeUpdaterOptions() updater.Options {
	// The current interface is Simplified Chinese. Pin this language at launch
	// so the updater follows the app, independently of the OS locale.
	return updater.Options{Language: "zh-CN", Interval: 24 * time.Hour}
}

type updateController struct {
	main   *mygo.Window
	state  desktop.UpdateSnapshot
	off    func()
	closed bool // main thread
}

func newUpdateController(main *mygo.Window) *updateController {
	b := &updateController{main: main}
	b.refresh()
	b.off = updater.OnChange(func() {
		if !b.closed {
			b.refresh()
			main.Invalidate()
		}
	})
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
}
