package desktop

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const releasesURL = "https://github.com/shiuoei/stools/releases"

type UpdateSnapshot struct {
	Packaged         bool
	Enabled          bool
	AutomaticChecks  bool
	LastCheck        time.Time
	AvailableVersion string
}

// MyGo's native updater owns checking, installation and its window. All callbacks
// here run on the main thread; Snapshot reads the app adapter's cached state.
type UpdateActions struct {
	Check              func()
	SetAutomaticChecks func(bool)
	Snapshot           func() UpdateSnapshot
	OpenURL            func(string) error
}

func (s *Shell) checkUpdate() {
	if !s.closed && s.d.Updates != nil && s.d.Updates.Check != nil {
		s.d.Updates.Check()
	}
}

func (s *Shell) openUpdateURL(target string) {
	if s.d.Updates != nil && s.d.Updates.OpenURL != nil {
		if err := s.d.Updates.OpenURL(target); err != nil {
			s.updateStatus = "打开 GitHub 发布页失败，请检查默认浏览器"
		}
	}
}

func (s *Shell) updatePanel(c *ui.Context, p Palette) {
	a := s.d.Updates
	state := UpdateSnapshot{}
	if a != nil && a.Snapshot != nil {
		state = a.Snapshot()
	}
	panel(c, p).Grow(1).MinHeight(0).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "应用更新").FontSize(16).Bold().Grow(1)
			ui.Button(c, "检查更新").Disabled(a == nil || a.Check == nil).OnClick(s.checkUpdate)
			ui.Button(c, "GitHub 发布页").Disabled(a == nil || a.OpenURL == nil).OnClick(func() { s.openUpdateURL(releasesURL) })
		})
		automatic := state.AutomaticChecks
		ui.Checkbox(c, &automatic, "自动检查更新").Disabled(!state.Enabled || a == nil || a.SetAutomaticChecks == nil).
			OnClick(func() {
				if !s.closed {
					a.SetAutomaticChecks(automatic)
				}
			})
		ui.Text(c, "启动 10 秒后检查，之后每天一次；下载后验签安装，可稍后重启。").FontSize(13).TextColor(p.Theme.TextMuted)
		status := s.updateStatus
		if status == "" {
			switch {
			case !state.Packaged:
				status = "开发版不支持自动更新，手动检查可查看说明。"
			case !state.Enabled:
				status = "当前安装位置不可自动更新，请检查更新窗口中的说明。"
			case state.AvailableVersion != "":
				status = "发现新版本 " + state.AvailableVersion + "，打开更新窗口可查看详情。"
			default:
				status = "更新通过 GitHub Releases 分发，安装前使用内置公钥验签。"
			}
		}
		ui.Text(c, status).Role(ui.RoleStatus).FontSize(13).TextColor(p.Theme.TextMuted)
		if !state.LastCheck.IsZero() {
			ui.Text(c, "最近检查  "+state.LastCheck.Local().Format("2006-01-02 15:04")).FontSize(12).TextColor(p.Theme.TextMuted)
		}
	})
}
