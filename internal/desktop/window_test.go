package desktop

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/settings"
	"github.com/shiuoei/stools/internal/tool/directory"
)

func TestWindowSettingsSaveAndKeepStartupIndependent(t *testing.T) {
	s, _ := fixture(t)
	var saved []settings.Preferences
	var callbacks []func(error)
	var applied settings.WindowPreferences
	quits := 0
	s.d.Window = &WindowActions{TrayAvailable: func() bool { return true }, Changed: func(p settings.WindowPreferences) { applied = p }, Quit: func() { quits++ }}
	s.d.SavePreferences = func(p settings.Preferences, done func(error)) {
		saved = append(saved, p)
		callbacks = append(callbacks, done)
	}
	s.d.Startup.Read = func(_ context.Context, done func(bool, error)) { done(true, nil) }
	s.d.Startup.Set = func(context.Context, bool, func(bool, error)) { t.Fatal("window preference modified OS startup") }
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "设置")
	click(t, tt, "退出应用")
	if applied.CloseAction != "exit" || len(saved) != 1 {
		t.Fatal("close action was not applied and saved")
	}
	click(t, tt, "登录启动后隐藏主窗口")
	if len(saved) != 1 {
		t.Fatal("disabled login switch accepted change")
	}
	click(t, tt, "隐藏到托盘")
	click(t, tt, "登录启动后隐藏主窗口")
	if !applied.HideOnLogin || applied.CloseAction != "tray" || !saved[2].Window.HideOnLogin {
		t.Fatal("login visibility preference missing")
	}
	callbacks[2](errors.New("disk failure"))
	callbacks[0](nil)
	tt.Frame()
	if !tt.HasText("设置保存失败，本次选择仅对当前会话生效") {
		t.Fatal("stale save hid latest failure")
	}
	click(t, tt, "退出 STools")
	if quits != 1 {
		t.Fatal("explicit quit not routed")
	}
	s.Close()
	callbacks[1](nil)
}

func TestFilesQuitWaitsForActualCompletion(t *testing.T) {
	s, queue := fixture(t)
	started := make(chan struct{})
	returned := make(chan struct{})
	settled := 0
	s.d.FilesSettled = func() { settled++ }
	s.directoryWork("test", func(ctx context.Context, _ func(directory.Progress)) (directoryOutcome, error) {
		close(started)
		<-ctx.Done()
		<-returned // an already-started platform operation must finish
		return directoryOutcome{}, ctx.Err()
	}, func(directoryOutcome, error) {})
	<-started
	if !s.StopFilesForQuit() || settled != 0 || !s.group.running {
		t.Fatal("quit skipped in-flight operation")
	}
	close(returned)
	select {
	case done := <-queue:
		done()
	case <-time.After(5 * time.Second):
		t.Fatal("file completion missing")
	}
	if settled != 1 || s.StopFilesForQuit() {
		t.Fatal("quit was not notified after task settled")
	}
}

func TestWindowNoticePreservesViewport(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		s, _ := fixture(t)
		s.prefs.Theme = theme
		s.OpenSettings()
		s.SetWindowNotice("托盘暂不可用，主窗口已保留；可在设置中退出 STools。")
		tt := ui.NewTester(s.View, 1100, 680)
		for _, a := range tt.AccessAll() {
			if a.Role != ui.RoleButton && a.Role != ui.RoleSwitch {
				continue
			}
			b := a.Bounds
			if b.Y < 0 || b.Y+b.H > 680 || b.X < 0 || b.X+b.W > 1100 {
				t.Fatalf("%s outside viewport: %s %+v", theme, a.Name, b)
			}
		}
		click(t, tt, "关闭提示")
		if s.windowNotice != "" {
			t.Fatal("notice could not be dismissed")
		}
	}
}

func TestFileDialogCompletionUnblocksQuit(t *testing.T) {
	s, _ := fixture(t)
	settled := 0
	s.d.FilesSettled = func() { settled++ }
	var finish func(string, error)
	s.d.Directory = &DirectoryActions{Pick: func(_ context.Context, done func(string, error)) { finish = done }}
	s.pickDirectory(false)
	if !s.StopFilesForQuit() {
		t.Fatal("active picker not guarded")
	}
	finish("", context.Canceled)
	if settled != 1 || s.group.running {
		t.Fatal("canceled picker did not unblock quit")
	}
}
