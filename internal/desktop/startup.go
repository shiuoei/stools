package desktop

import (
	"context"

	"github.com/egoist/mygo/ui"
)

// StartupActions return the actual system state on the UI thread, including
// after a failed change. No duplicate preference is stored in settings.json.
type StartupActions struct {
	Unavailable string
	Read        func(context.Context, func(bool, error))
	Set         func(context.Context, bool, func(bool, error))
}

type startupState struct {
	enabled bool
	loaded  bool
	busy    bool
	status  string
	job     uint64
	cancel  context.CancelFunc
}

func (s *Shell) startupAvailable() bool {
	a := s.d.Startup
	return a != nil && a.Unavailable == "" && a.Read != nil && a.Set != nil
}

// RefreshStartup rechecks changes made in the operating system's startup list.
func (s *Shell) RefreshStartup() {
	if s.closed || s.startup.busy || !s.startupAvailable() {
		return
	}
	ctx, done := s.beginStartup(false)
	s.d.Startup.Read(ctx, done)
}

func (s *Shell) setStartup(enabled bool) {
	if s.closed || s.startup.busy || !s.startup.loaded || !s.startupAvailable() {
		return
	}
	ctx, done := s.beginStartup(true)
	s.d.Startup.Set(ctx, enabled, done)
}

func (s *Shell) beginStartup(changing bool) (context.Context, func(bool, error)) {
	a := &s.startup
	if a.cancel != nil {
		a.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.job++
	job := a.job
	a.busy = true
	a.status = "正在读取启动设置…"
	if changing {
		a.status = "正在更新启动设置…"
	}
	return ctx, func(enabled bool, err error) {
		if s.closed || ctx.Err() != nil || a.job != job {
			return
		}
		cancel()
		a.enabled, a.loaded, a.busy = enabled, true, false
		if !changing && err != nil {
			a.loaded = false
		}
		switch {
		case err != nil:
			a.status = "启动设置未完成，请检查系统启动项权限后重试"
		case enabled:
			a.status = "已开启，下次登录系统时自动打开 STools"
		default:
			a.status = "已关闭开机自启"
		}
	}
}

func (s *Shell) startupSettings(c *ui.Context, p Palette) {
	panel(c, p).Padding(16).Gap(10).Children(func() {
		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Gap(6).Children(func() {
				ui.Text(c, "开机自启").FontSize(16).Bold()
				ui.Text(c, "登录系统时启动 STools，可选择后台运行。").FontSize(13).TextColor(p.Theme.TextMuted)
			})
			ui.Switch(c, &s.startup.enabled).Label("启用开机自启").Disabled(!s.startupAvailable() || !s.startup.loaded || s.startup.busy).
				OnClick(func() { s.setStartup(s.startup.enabled) })
		})
		status := s.startup.status
		if !s.startupAvailable() {
			status = "当前运行方式不支持开机自启"
			if s.d.Startup != nil && s.d.Startup.Unavailable != "" {
				status = s.d.Startup.Unavailable
			}
		}
		ui.Row(c).Gap(12).Children(func() {
			ui.Text(c, status).Role(ui.RoleStatus).FontSize(12).TextColor(p.Theme.TextMuted).Grow(1)
			ui.Button(c, "刷新启动状态").Disabled(!s.startupAvailable() || s.startup.busy).OnClick(s.RefreshStartup)
		})
		s.windowSettings(c, p)
	})
}
