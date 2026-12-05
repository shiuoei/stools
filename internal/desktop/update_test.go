package desktop

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestNativeUpdaterActions(t *testing.T) {
	s, _ := fixture(t)
	s.page = "about"
	checks := 0
	automatic := true
	s.d.Updates.Check = func() { checks++ }
	s.d.Updates.Snapshot = func() UpdateSnapshot {
		return UpdateSnapshot{Packaged: true, Enabled: true, AutomaticChecks: automatic}
	}
	s.d.Updates.SetAutomaticChecks = func(value bool) { automatic = value }
	var opened string
	s.d.Updates.OpenURL = func(target string) error { opened = target; return nil }
	tt := ui.NewTester(s.View, 1100, 680)
	if checks != 0 {
		t.Fatal("view initiated a check")
	}
	click(t, tt, "检查更新")
	if checks != 1 {
		t.Fatal("native updater was not invoked")
	}
	click(t, tt, "自动检查更新")
	if automatic {
		t.Fatal("automatic checks were not disabled")
	}
	click(t, tt, "自动检查更新")
	if !automatic {
		t.Fatal("automatic checks were not enabled")
	}
	click(t, tt, "GitHub 发布页")
	if opened != releasesURL {
		t.Fatal("wrong release page")
	}
	s.d.Updates.OpenURL = func(string) error { return errors.New("browser unavailable") }
	click(t, tt, "GitHub 发布页")
	if !tt.HasText("打开 GitHub 发布页失败，请检查默认浏览器") {
		t.Fatal("missing browser error")
	}
	s.Close()
	s.checkUpdate()
	if checks != 1 {
		t.Fatal("closed shell requested update")
	}
}

func TestUpdaterDevelopmentAndReadOnlyLocations(t *testing.T) {
	for _, packaged := range []bool{false, true} {
		s, _ := fixture(t)
		s.page = "about"
		s.d.Updates.Snapshot = func() UpdateSnapshot { return UpdateSnapshot{Packaged: packaged} }
		s.d.Updates.SetAutomaticChecks = func(bool) { t.Fatal("unavailable automatic setting changed") }
		checks := 0
		s.d.Updates.Check = func() { checks++ }
		tt := ui.NewTester(s.View, 1100, 680)
		click(t, tt, "自动检查更新")
		click(t, tt, "检查更新")
		if checks != 1 {
			t.Fatal("manual check should let the native updater explain availability")
		}
		want := "开发版不支持自动更新，手动检查可查看说明。"
		if packaged {
			want = "当前安装位置不可自动更新，请检查更新窗口中的说明。"
		}
		if !tt.HasText(want) {
			t.Fatal("wrong availability message")
		}
	}
}
