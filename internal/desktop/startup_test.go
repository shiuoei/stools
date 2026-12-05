package desktop

import (
	"context"
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestStartupSettingUsesSystemState(t *testing.T) {
	s, _ := fixture(t)
	actual := true
	var complete func(bool, error)
	writes := 0
	s.d.SavePreferences = nil // Startup changes must not write JSON preferences.
	s.d.Startup = &StartupActions{
		Read: func(_ context.Context, done func(bool, error)) { done(actual, nil) },
		Set: func(_ context.Context, enabled bool, done func(bool, error)) {
			writes++
			if enabled {
				t.Fatal("expected disable request")
			}
			complete = done
		},
	}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "设置")
	if !s.startup.enabled || !s.startup.loaded || writes != 0 {
		t.Fatal("opening settings did not read system state without writing")
	}
	click(t, tt, "启用开机自启")
	if !s.startup.busy || writes != 1 {
		t.Fatal("missing startup change")
	}
	click(t, tt, "启用开机自启")
	if writes != 1 {
		t.Fatal("busy switch accepted another change")
	}
	complete(true, errors.New("denied"))
	tt.Frame()
	if !s.startup.enabled || s.startup.busy || !tt.HasText("启动设置未完成，请检查系统启动项权限后重试") {
		t.Fatal("failed change did not restore actual system state")
	}
	click(t, tt, "启用开机自启")
	actual = false
	complete(actual, nil)
	tt.Frame()
	if s.startup.enabled || !tt.HasText("已关闭开机自启") {
		t.Fatal("successful change did not update state")
	}
	actual = true // Changed externally in the operating system.
	click(t, tt, "刷新启动状态")
	if !s.startup.enabled || writes != 2 {
		t.Fatal("refresh did not reflect external changes without writing")
	}
	actual = false
	click(t, tt, "刷新启动状态")
	s.d.Startup.Set = func(_ context.Context, enabled bool, done func(bool, error)) {
		if !enabled {
			t.Fatal("expected enable request")
		}
		actual = enabled
		done(actual, nil)
	}
	click(t, tt, "启用开机自启")
	if !s.startup.enabled || !tt.HasText("已开启，下次登录系统时自动打开 STools") {
		t.Fatal("enable did not update actual system state")
	}
}

func TestStartupCloseCancelsAndIgnoresLateResult(t *testing.T) {
	s, _ := fixture(t)
	var ctx context.Context
	var complete func(bool, error)
	s.d.Startup.Read = func(c context.Context, done func(bool, error)) { ctx, complete = c, done }
	s.RefreshStartup()
	s.Close()
	if ctx.Err() == nil {
		t.Fatal("startup work was not canceled")
	}
	complete(true, nil)
	if s.startup.enabled || s.startup.loaded {
		t.Fatal("closed shell accepted startup result")
	}
}

func TestStartupUnavailableAndReadFailure(t *testing.T) {
	s, _ := fixture(t)
	s.d.Startup = &StartupActions{Unavailable: "开发版不注册开机自启，请在打包版中设置"}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "设置")
	click(t, tt, "启用开机自启")
	if !tt.HasText(s.d.Startup.Unavailable) || s.startup.enabled || s.startup.busy {
		t.Fatal("unavailable startup setting is not safely disabled")
	}
	s.d.Startup = &StartupActions{
		Read: func(_ context.Context, done func(bool, error)) { done(false, errors.New("read failed")) },
		Set:  func(context.Context, bool, func(bool, error)) { t.Fatal("set after failed read") },
	}
	s.RefreshStartup()
	tt.Frame()
	click(t, tt, "启用开机自启")
	if s.startup.loaded || s.startup.busy {
		t.Fatal("failed read allowed a startup change")
	}
}
