package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/settings"
	"github.com/shiuoei/stools/internal/tool"
)

// WindowActions are composed by app; snapshots and callbacks run on the UI thread.
type WindowActions struct {
	TrayAvailable func() bool
	Changed       func(settings.WindowPreferences)
	Quit          func()
}

func (s *Shell) trayAvailable() bool {
	return s.d.Window != nil && s.d.Window.TrayAvailable != nil && s.d.Window.TrayAvailable()
}

func (s *Shell) setWindowPreferences(p settings.WindowPreferences) {
	if s.closed || p.Validate() != nil {
		return
	}
	s.prefs.Window = p
	if s.d.Window != nil && s.d.Window.Changed != nil {
		s.d.Window.Changed(p)
	}
	s.windowSave++
	id := s.windowSave
	s.settingsStatus = "正在保存…"
	s.d.SavePreferences(s.prefs.Clone(), func(err error) {
		if s.closed || s.windowSave != id {
			return
		}
		s.settingsStatus = "窗口设置已保存"
		if err != nil {
			s.settingsStatus = "设置保存失败，本次选择仅对当前会话生效"
		}
	})
}

func (s *Shell) windowSettings(c *ui.Context, p Palette) {
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "关闭主窗口时").FontSize(13).Grow(1)
		for _, option := range []struct{ id, label string }{{"tray", "隐藏到托盘"}, {"exit", "退出应用"}} {
			b := ui.Button(c.Key(option.id), option.label)
			if s.prefs.Window.CloseAction == option.id {
				b.Background(p.Selected).TextColor(p.Theme.Accent)
			}
			b.OnClick(func() { next := s.prefs.Window; next.CloseAction = option.id; s.setWindowPreferences(next) })
		}
	})
	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "登录启动时在后台运行").FontSize(13).Grow(1)
		ui.Switch(c, &s.prefs.Window.HideOnLogin).Label("登录启动后隐藏主窗口").
			Disabled(!s.trayAvailable() || s.prefs.Window.CloseAction != "tray" || !s.startup.loaded || !s.startup.enabled || s.startup.busy).
			OnClick(func() { s.setWindowPreferences(s.prefs.Window) })
		ui.Button(c, "退出 STools").Disabled(s.d.Window == nil || s.d.Window.Quit == nil).OnClick(func() { s.d.Window.Quit() })
	})
}

// OpenSettings and OpenRecording are explicit foreground navigation actions.
func (s *Shell) OpenSettings() {
	if s.closed {
		return
	}
	s.leaveCutout()
	s.closeRecordingPreview()
	s.PauseCustoms()
	if s.page == "ports" {
		s.leavePorts()
	}
	s.page = "settings"
	s.RefreshStartup()
}

func (s *Shell) OpenRecording() {
	if s.CanTrayRecording() {
		s.launch(tool.RecorderToolID)
	}
}

func (s *Shell) CanTrayRecording() bool {
	return !s.closed && !s.capture.busy && s.d.Recorder != nil && s.d.Recorder.Supported
}

func (s *Shell) SetWindowNotice(message string) {
	if !s.closed {
		s.windowNotice = message
	}
}

func (s *Shell) CanTrayCapture() bool {
	return !s.closed && !s.capture.busy && !s.recording.running && s.d.Capture != nil
}

// File work observes cancellation between files, but an in-flight OS operation
// must report its actual result before the native loop is stopped.
func (s *Shell) StopFilesForQuit() bool {
	if !s.group.running {
		return false
	}
	if s.group.cancel != nil {
		s.group.cancel()
	}
	return true
}

func (s *Shell) notifyFilesSettled() {
	if s.d.FilesSettled != nil {
		s.d.FilesSettled()
	}
}
