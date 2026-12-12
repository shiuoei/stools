package app

import (
	"github.com/egoist/mygo"
	"github.com/shiuoei/stools/internal/desktop"
	"github.com/shiuoei/stools/internal/settings"
)

// visibilityIntent belongs to the native main thread. Temporary workflows do
// not change it; a later explicit user action invalidates their restore token.
type visibilityIntent struct {
	hidden     bool
	generation uint64
	quitting   bool
}

func (v *visibilityIntent) choose(hidden bool) {
	v.hidden = hidden
	v.generation++
}

func (v *visibilityIntent) mayRestore(generation uint64) bool {
	return !v.quitting && !v.hidden && v.generation == generation
}

type lifecycleController struct {
	main                      *mygo.Window
	shell                     *desktop.Shell
	records                   *recorderController
	tray                      *trayController
	prefs                     settings.WindowPreferences
	visibility                visibilityIntent
	pendingQuit, waitingFiles bool
}

func (b *lifecycleController) showMain() {
	if b.visibility.quitting {
		return
	}
	b.visibility.choose(false)
	b.restoreMain()
}

func (b *lifecycleController) restoreMain() {
	b.main.Show()
	if b.main.IsMinimized() {
		b.main.Restore()
	}
	b.main.Focus()
}

func (b *lifecycleController) hideForWorkflow() func() {
	generation := b.visibility.generation
	b.main.Hide()
	return func() {
		if b.visibility.mayRestore(generation) {
			b.restoreMain()
		}
	}
}

func (b *lifecycleController) requestQuit() {
	if b.visibility.quitting || b.pendingQuit {
		return
	}
	b.pendingQuit = true
	mygo.App.Quit()
}

func (b *lifecycleController) cancelPendingQuit() {
	b.pendingQuit = false
	b.waitingFiles = false
}

func (b *lifecycleController) filesSettled() {
	if !b.waitingFiles || b.visibility.quitting {
		return
	}
	b.waitingFiles = false
	if b.pendingQuit {
		mygo.App.Quit()
	}
}

func (b *lifecycleController) beforeClose(e *mygo.CloseEvent) {
	if b.visibility.quitting {
		return
	}
	e.PreventDefault()
	if b.pendingQuit {
		return
	}
	if b.prefs.CloseAction == "exit" {
		b.requestQuit()
		return
	}
	if b.tray == nil || !b.tray.available() {
		b.showMain()
		b.shell.OpenSettings()
		b.shell.SetWindowNotice("托盘暂不可用，主窗口已保留；可在设置中退出 STools。")
		return
	}
	b.visibility.choose(true)
	b.main.Hide()
	b.tray.notifyHidden()
}

// permitQuit runs every veto before application-owned resources are closed.
// A SDK relaunch has no public reason field. When vetoed, it must be retried
// from its original updater window, never replaced with an ordinary Quit.
func (b *lifecycleController) permitQuit(e *mygo.QuitEvent) bool {
	// OnClosed also sets this flag if the native window was destroyed outside
	// the normal close request. Its canceled workers cannot publish into a
	// closed shell, so waiting for their UI completion would strand the process.
	if b.visibility.quitting {
		return true
	}
	if !e.SessionEnding {
		if b.shell.StopFilesForQuit() {
			e.PreventDefault()
			b.waitingFiles = true
			b.showMain()
			b.shell.SetWindowNotice("正在停止文件任务，等待当前文件操作完成；若由更新发起，请完成后再次点击重新启动。")
			return false
		}
		if b.records.active || b.shell.RecordingNeedsAttention() {
			e.PreventDefault()
			if !b.pendingQuit {
				b.shell.SetWindowNotice("请先保存或放弃本次录像，再返回原入口重新退出或重新启动。")
			}
			b.records.requestQuit(b.pendingQuit)
			return false
		}
	}
	b.visibility.quitting = true
	b.pendingQuit = false
	return true
}
