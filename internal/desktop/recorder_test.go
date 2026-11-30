package desktop

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

func TestRecorderStartsBeforeSaveDialogAndRetainsCanceledSave(t *testing.T) {
	s, q := fixture(t)
	started := make(chan struct{})
	finish := make(chan struct{})
	work := filepath.Join(t.TempDir(), "recording.mp4")
	target := filepath.Join(t.TempDir(), "saved.mp4")
	saveCalls := 0
	s.d.Recorder = &RecorderActions{Supported: true,
		Prepare: func(_ context.Context, done func(string, error)) { done(work, nil) },
		Save: func(_ context.Context, source string, incomplete bool, _ func(int64, int64), done func(string, error)) {
			if incomplete {
				t.Fatal("verified recording marked incomplete")
			}
			saveCalls++
			if source != work {
				t.Fatal("save lost the recorded source")
			}
			if saveCalls == 1 {
				done("", nil)
			} else {
				done(target, nil)
			}
		},
		Run: func(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
			if c.FPS != 60 || c.Quality != "high" || recorder.GainPercent(c.SystemVolume) != 40 || recorder.GainPercent(c.MicrophoneVolume) != 150 {
				t.Error("recording lost configured quality, rate or volumes")
			}
			if !c.ClickEffects || !c.KeyEffects {
				t.Error("recording lost opted-in effects")
			}
			if c.SystemDevice != "chosen-output" || c.MicrophoneDevice != "chosen-input" {
				t.Error("recording lost selected endpoints")
			}
			emit(recorder.Event{State: "started"})
			close(started)
			<-ctx.Done()
			emit(recorder.Event{State: "finalizing"})
			<-finish
			emit(recorder.Event{State: "completed", Path: c.Output, Warning: "测试设备中断"})
			return nil
		},
	}
	s.page = "recorder"
	s.recording.sources = []recorder.Source{{Kind: "monitor", Handle: 1, Name: "合成显示器", Width: 1920, Height: 1080}}
	s.recording.selected = 0
	s.recording.frameRate = 1
	s.recording.quality = 2
	s.recording.systemVolume = 40
	s.recording.micVolume = 150
	s.recording.clicks = true
	s.recording.keys = true
	s.recording.systemID = "chosen-output"
	s.recording.micID = "chosen-input"
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "开始录制")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("recording not started")
	}
	if !s.recording.running || saveCalls != 0 {
		t.Fatal("save dialog appeared before recording")
	}
	click(t, tt, "停止录制并保存")
	if !s.recording.running || saveCalls != 0 {
		t.Fatal("stop was treated as an immediately saved video")
	}
	close(finish)
	s.recordWorkers.Wait()
	for len(q) > 0 {
		(<-q)()
	}
	tt.Frame()
	if s.recording.running || !s.recording.pending || saveCalls != 1 || s.recording.event.Path != work {
		t.Fatal("canceling save lost the unsaved video")
	}
	click(t, tt, "保存录像")
	if s.recording.pending || saveCalls != 2 || s.recording.event.Path != target {
		t.Fatal("retry did not save the same recording")
	}
	if s.recording.event.Warning == "" {
		t.Fatal("saving lost interruption warning")
	}
}

func TestRecorderSaveProgressCancelRetryAndLateResults(t *testing.T) {
	s, _ := fixture(t)
	s.page = "recorder"
	s.recording.pending = true
	path := filepath.Join(t.TempDir(), "recording.mp4")
	s.recording.event = recorder.Event{State: "completed", Path: path}
	var progress func(int64, int64)
	var complete func(string, error)
	var saveContext context.Context
	s.d.Recorder = &RecorderActions{Save: func(ctx context.Context, _ string, _ bool, p func(int64, int64), done func(string, error)) {
		saveContext, progress, complete = ctx, p, done
	}}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "保存录像")
	progress(25, 100)
	tt.Frame()
	if !s.recording.saveCopying || s.recording.saveCopied != 25 {
		t.Fatal("save progress not shown")
	}
	click(t, tt, "取消保存")
	if saveContext.Err() == nil || !s.recording.saving {
		t.Fatal("cancel lost worker lifetime tracking")
	}
	oldProgress := progress
	complete("", context.Canceled)
	tt.Frame()
	if !s.recording.pending || s.recording.event.Path != path || s.recording.saving {
		t.Fatal("canceled save lost original")
	}
	click(t, tt, "保存录像")
	oldProgress(100, 100)
	if s.recording.saveCopying || s.recording.saveCopied != 0 {
		t.Fatal("late progress affected new save")
	}
	progress(100, 100)
	complete(filepath.Join(t.TempDir(), "saved.mp4"), nil)
	if s.recording.pending || s.recording.saving {
		t.Fatal("save retry failed")
	}
}

func TestRecorderParameterControls(t *testing.T) {
	s, _ := fixture(t)
	s.page = "recorder"
	s.d.Recorder = &RecorderActions{Supported: true}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "录制参数")
	click(t, tt, "60 fps")
	click(t, tt, "清晰")
	click(t, tt, "完成参数设置")
	if s.recording.frameRate != 1 || s.recording.quality != 2 || s.recording.qualityOpen {
		t.Fatal("parameter selection lost")
	}
}

func TestPreviewRecorderQualityAndSaving(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, mode := range []string{"quality", "saving"} {
			for _, size := range []struct{ w, h int }{{1280, 760}, {1100, 680}} {
				s, _ := fixture(t)
				s.page = "recorder"
				s.prefs.Theme = theme
				s.d.Recorder = &RecorderActions{Supported: true}
				s.recording.frameRate = 1
				s.recording.quality = 2
				if mode == "quality" {
					s.recording.qualityOpen = true
				} else {
					s.recording.pending = true
					s.recording.saving = true
					s.recording.saveCopying = true
					s.recording.saveCopied = 25 << 20
					s.recording.saveTotal = 100 << 20
					s.recording.event = recorder.Event{State: "completed", Path: filepath.Join(t.TempDir(), "recording.mp4")}
				}
				tt := ui.NewTester(s.View, size.w, size.h)
				for _, a := range tt.AccessAll() {
					if a.Role == ui.RoleButton {
						b := a.Bounds
						if b.X < 0 || b.Y < 0 || b.X+b.W > float32(size.w)+1 || b.Y+b.H > float32(size.h)+1 {
							t.Fatalf("recording controls outside viewport: %s", a.Name)
						}
					}
				}
				if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" && size.w == 1100 {
					f, err := os.Create(filepath.Join(dir, "recorder-"+mode+"-"+theme+".png"))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(f, tt.Image())
					closeErr := f.Close()
					if err != nil || closeErr != nil {
						t.Fatal("recording preview failed")
					}
				}
			}
		}
	}
}

func TestRecorderCanPreserveIncompleteFileWithoutPlayback(t *testing.T) {
	s, q := fixture(t)
	partial := filepath.Join(t.TempDir(), "unfinished.partial.mp4")
	target := filepath.Join(t.TempDir(), "preserved.partial.mp4")
	calls := 0
	s.d.Recorder = &RecorderActions{Supported: true,
		Prepare: func(_ context.Context, done func(string, error)) {
			done(filepath.Join(t.TempDir(), "recording.mp4"), nil)
		},
		Run: func(_ context.Context, _ recorder.Config, emit func(recorder.Event)) error {
			emit(recorder.Event{State: "starting", Path: partial})
			return errors.New("generated finalization failure")
		},
		Save: func(_ context.Context, source string, incomplete bool, _ func(int64, int64), done func(string, error)) {
			if source != partial || !incomplete {
				t.Fatal("incomplete media treated as playable video")
			}
			calls++
			if calls == 1 {
				done("", nil)
			} else {
				done(target, nil)
			}
		},
	}
	s.page = "recorder"
	s.recording.sources = []recorder.Source{{Kind: "monitor", Handle: 1, Width: 640, Height: 480}}
	s.recording.selected = 0
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "开始录制")
	s.recordWorkers.Wait()
	for len(q) > 0 {
		(<-q)()
	}
	tt.Frame()
	if !s.recording.pending || calls != 0 {
		t.Fatal("failed video was discarded or automatically exported")
	}
	click(t, tt, "另存未完成文件")
	if !s.recording.pending {
		t.Fatal("canceling preservation lost partial video")
	}
	click(t, tt, "另存未完成文件")
	tt.Frame()
	if s.recording.pending || s.recording.event.State != "preserved" || s.recording.event.Path != target || tt.HasText("播放视频") {
		t.Fatal("preserved partial file became a successful recording")
	}
}

func TestRecorderEffectsAreOffUntilEnabled(t *testing.T) {
	s, _ := fixture(t)
	s.page = "recorder"
	s.d.Recorder = &RecorderActions{Supported: true}
	tt := ui.NewTester(s.View, 1100, 680)
	if s.recording.keys || s.recording.clicks {
		t.Fatal("input effects enabled by default")
	}
	click(t, tt, "演示效果")
	click(t, tt, "显示鼠标点击动画")
	click(t, tt, "显示快捷键字幕")
	click(t, tt, "完成效果设置")
	if !s.recording.keys || !s.recording.clicks || s.recording.effectsOpen {
		t.Fatal("effects choices lost")
	}
}

func TestRecorderPauseWaitsForEngineAndHandlesCoalescedResume(t *testing.T) {
	s, _ := fixture(t)
	s.page = "recorder"
	s.d.Recorder = &RecorderActions{Supported: true, RunControlled: func(context.Context, recorder.Config, <-chan bool, func(recorder.Event)) error { return nil }}
	s.recording.running = true
	s.recording.event = recorder.Event{State: "recording", Elapsed: time.Second}
	s.recording.pauseRequests = make(chan bool, 1)
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "暂停录制")
	if !<-s.recording.pauseRequests || !s.recording.pausePending || s.recording.paused {
		t.Fatal("pause did not wait for engine confirmation")
	}
	s.applyRecordingEvent(recorder.Event{State: "recording", Elapsed: time.Second})
	if !s.recording.pausePending {
		t.Fatal("old progress acknowledged pause")
	}
	s.applyRecordingEvent(recorder.Event{State: "paused", Elapsed: time.Second})
	tt.Frame()
	if !s.recording.paused || s.recording.pausePending {
		t.Fatal("pause confirmation lost")
	}
	click(t, tt, "继续录制")
	if <-s.recording.pauseRequests || !s.recording.pausePending {
		t.Fatal("resume not requested")
	}
	s.applyRecordingEvent(recorder.Event{State: "paused", Elapsed: time.Second})
	if !s.recording.pausePending {
		t.Fatal("late paused progress acknowledged resume")
	}
	s.applyRecordingEvent(recorder.Event{State: "recording", Elapsed: 1100 * time.Millisecond})
	if s.recording.pausePending || s.recording.paused {
		t.Fatal("coalesced resumed event left pending state")
	}
}

func TestRecorderRecoveryKeepsCancelAndVerifiedSaveSeparate(t *testing.T) {
	s, _ := fixture(t)
	s.page = "recorder"
	var done func(recorder.Event, error)
	var recoveryContext context.Context
	var saveCalled bool
	s.d.Recorder = &RecorderActions{Supported: true, Recover: func(ctx context.Context, _ func(recorder.Event), cb func(recorder.Event, error)) {
		done = cb
		recoveryContext = ctx
	}, Save: func(_ context.Context, _ string, incomplete bool, _ func(int64, int64), cb func(string, error)) {
		saveCalled = true
		if incomplete {
			t.Fatal("verified recovery marked incomplete")
		}
		cb("", nil)
	}}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "恢复录像")
	if !s.RecordingNeedsAttention() {
		t.Fatal("recovery missing exit guard")
	}
	click(t, tt, "取消恢复")
	if recoveryContext.Err() == nil {
		t.Fatal("recovery cancel did not reach worker")
	}
	done(recorder.Event{}, context.Canceled)
	tt.Frame()
	if s.recording.pending || s.recording.recovering || saveCalled {
		t.Fatal("canceled recovery opened save")
	}
	click(t, tt, "恢复录像")
	done(recorder.Event{State: "completed", Path: filepath.Join(t.TempDir(), "verified.mp4"), Frames: 30}, nil)
	if !s.recording.pending || !saveCalled || s.recording.recovering {
		t.Fatal("verified recovery was not retained after canceled save")
	}
}

func TestPreviewRecorderPaused(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		s, _ := fixture(t)
		s.page = "recorder"
		s.prefs.Theme = theme
		s.d.Recorder = &RecorderActions{Supported: true, RunControlled: func(context.Context, recorder.Config, <-chan bool, func(recorder.Event)) error { return nil }}
		s.recording.running = true
		s.recording.paused = true
		s.recording.event = recorder.Event{State: "paused", Elapsed: 83 * time.Second}
		s.recording.status = "已暂停 · 00:01:23"
		tt := ui.NewTester(s.View, 1100, 680)
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleButton {
				b := a.Bounds
				if b.X < 0 || b.Y < 0 || b.X+b.W > 1101 || b.Y+b.H > 681 {
					t.Fatal("paused controls outside viewport")
				}
			}
		}
		if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" {
			f, err := os.Create(filepath.Join(dir, "recorder-paused-"+theme+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			closeErr := f.Close()
			if err != nil || closeErr != nil {
				t.Fatal("paused preview failed")
			}
		}
	}
}

func TestPreviewRecorderEffects(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		s, _ := fixture(t)
		s.page = "recorder"
		s.prefs.Theme = theme
		s.d.Recorder = &RecorderActions{Supported: true}
		s.recording.effectsOpen = true
		s.recording.clicks = true
		s.recording.keys = true
		tt := ui.NewTester(s.View, 1100, 680)
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleButton {
				b := a.Bounds
				if b.X < 0 || b.Y < 0 || b.X+b.W > 1101 || b.Y+b.H > 681 {
					t.Fatal("effects dialog exceeded viewport")
				}
			}
		}
		if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" {
			f, err := os.Create(filepath.Join(dir, "recorder-effects-"+theme+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			closeErr := f.Close()
			if err != nil || closeErr != nil {
				t.Fatal("effects preview failed")
			}
		}
	}
}

func TestRecorderPreparationFailureAndLateResults(t *testing.T) {
	s, q := fixture(t)
	called := false
	s.d.Recorder = &RecorderActions{Supported: true, Prepare: func(_ context.Context, done func(string, error)) { done("", nil) }, Run: func(context.Context, recorder.Config, func(recorder.Event)) error { called = true; return nil }}
	s.recording.sources = []recorder.Source{{Kind: "monitor", Handle: 1, Width: 640, Height: 480}}
	s.recording.selected = 0
	s.startRecording()
	if called || s.recording.running {
		t.Fatal("failed preparation started the helper")
	}
	s.d.Recorder.Sources = func(context.Context, bool) ([]recorder.Source, error) {
		return []recorder.Source{{Kind: "monitor", Handle: 2}}, nil
	}
	s.refreshRecordingSources()
	s.Close()
	s.recordWorkers.Wait()
	for len(q) > 0 {
		(<-q)()
	}
	if len(s.recording.sources) != 1 || s.recording.sources[0].Handle != 1 {
		t.Fatal("closed shell accepted a source result")
	}
}

func TestRecorderDiscardRequiresConfirmation(t *testing.T) {
	s, _ := fixture(t)
	discarded := false
	s.d.Recorder = &RecorderActions{Supported: true, Discard: func(done func()) { discarded = true; done() }}
	s.page = "recorder"
	s.recording.pending = true
	s.recording.event = recorder.Event{State: "completed", Path: filepath.Join(t.TempDir(), "recording.mp4")}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "放弃本次录像")
	if discarded || !s.recording.pending {
		t.Fatal("recording discarded without confirmation")
	}
	click(t, tt, "保留录像")
	if discarded || !s.recording.pending {
		t.Fatal("canceling discard lost recording")
	}
	click(t, tt, "放弃本次录像")
	click(t, tt, "确认放弃录像")
	if !discarded || s.recording.pending {
		t.Fatal("confirmed discard did not clear the pending video")
	}
}

func TestPreviewRecorder(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, z := range []struct{ w, h int }{{1280, 760}, {1100, 680}} {
			s, _ := fixture(t)
			s.page = "recorder"
			s.prefs.Theme = theme
			s.d.Recorder = &RecorderActions{Supported: true}
			s.recording.sources = []recorder.Source{{Kind: "monitor", Handle: 1, Name: "显示器 1 · 1920×1080", Width: 1920, Height: 1080}, {Kind: "monitor", Handle: 2, Name: "显示器 2 · 2560×1440", Width: 2560, Height: 1440}}
			s.recording.selected = 0
			tt := ui.NewTester(s.View, z.w, z.h)
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleButton {
					b := a.Bounds
					if b.W <= 0 || b.H <= 0 || b.X < 0 || b.Y < 0 || b.X+b.W > float32(z.w)+1 || b.Y+b.H > float32(z.h)+1 {
						t.Fatalf("control outside viewport: %s %+v", a.Name, b)
					}
				}
			}
			if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" && z.w == 1280 {
				f, err := os.Create(filepath.Join(dir, "recorder-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, tt.Image())
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					t.Fatal("preview save failed")
				}
			}
		}
	}
}

func TestPreviewUnsavedRecorder(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, z := range []struct{ w, h int }{{1280, 760}, {1100, 680}} {
			s, _ := fixture(t)
			s.page = "recorder"
			s.prefs.Theme = theme
			s.d.Recorder = &RecorderActions{Supported: true}
			s.recording.pending = true
			s.recording.status = "已取消保存，本次录像仍保留，可再次保存"
			s.recording.event = recorder.Event{State: "completed", Path: filepath.Join(t.TempDir(), "recording.mp4")}
			tt := ui.NewTester(s.View, z.w, z.h)
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleButton {
					b := a.Bounds
					if b.W <= 0 || b.H <= 0 || b.X < 0 || b.Y < 0 || b.X+b.W > float32(z.w)+1 || b.Y+b.H > float32(z.h)+1 {
						t.Fatalf("control outside viewport: %s %+v", a.Name, b)
					}
				}
			}
			if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" && z.w == 1280 {
				f, err := os.Create(filepath.Join(dir, "recorder-unsaved-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, tt.Image())
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					t.Fatal("preview save failed")
				}
			}
		}
	}
}
