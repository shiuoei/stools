package desktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

func TestRecorderAudioSelectionAndCancellation(t *testing.T) {
	s, q := fixture(t)
	started := make(chan recorder.Config, 1)
	s.d.Recorder = &RecorderActions{Supported: true,
		AudioDevices: func(context.Context) ([]recorder.AudioDevice, error) {
			return []recorder.AudioDevice{{ID: "output", Name: "测试扬声器"}, {ID: "input", Name: "测试麦克风", Input: true}}, nil
		},
		TestAudio: func(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
			emit(recorder.Event{State: "testing-audio", SystemLevel: 0.3, MicrophoneLevel: 0.5})
			started <- c
			<-ctx.Done()
			return nil
		},
	}
	s.page = "recorder"
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "声音设备与检测")
	s.recordWorkers.Wait()
	for len(q) > 0 {
		(<-q)()
	}
	tt.Frame()
	click(t, tt, "系统声音设备")
	click(t, tt, "测试扬声器 · 1")
	click(t, tt, "麦克风设备")
	click(t, tt, "测试麦克风 · 2")
	click(t, tt, "检测与录制系统声音")
	click(t, tt, "检测与录制麦克风")
	click(t, tt, "系统声音音量")
	tt.Key(0, ui.KeyHome)
	click(t, tt, "麦克风音量")
	tt.Key(0, ui.KeyEnd)
	click(t, tt, "检测声音（5 秒）")
	select {
	case c := <-started:
		if recorder.GainPercent(c.SystemVolume) != 0 || recorder.GainPercent(c.MicrophoneVolume) != 200 {
			t.Fatal("audio detection lost volume settings")
		}
		if c.SystemDevice != "output" || c.MicrophoneDevice != "input" || !c.SystemAudio || !c.Microphone {
			t.Fatal("audio test lost selected device IDs")
		}
	case <-time.After(time.Second):
		t.Fatal("audio test did not start")
	}
	for len(q) > 0 {
		(<-q)()
	}
	tt.Frame()
	if s.recording.micLevel != 0.5 {
		t.Fatal("meter not published")
	}
	click(t, tt, "完成声音设置")
	if !s.recording.audioTesting || !s.recording.audioStopping {
		t.Fatal("allowed overlapping capture before test helper exited")
	}
	s.recordWorkers.Wait()
	for len(q) > 0 {
		(<-q)()
	}
	if s.recording.audioOpen || s.recording.audioTesting || s.recording.micLevel != 0 {
		t.Fatal("closed dialog retained audio capture")
	}
	// A missing endpoint keeps its ID and is not silently replaced by default.
	s.d.Recorder.AudioDevices = func(context.Context) ([]recorder.AudioDevice, error) { return nil, nil }
	s.openRecordingAudio()
	s.recordWorkers.Wait()
	for len(q) > 0 {
		(<-q)()
	}
	tt.Frame()
	if s.recording.micID != "input" || !tt.HasText("所选设备不可用，请重新选择 ▾") {
		t.Fatal("refresh silently changed device")
	}
}

func TestRecorderAudioIgnoresLateResultsAfterClose(t *testing.T) {
	s, q := fixture(t)
	s.d.Recorder = &RecorderActions{AudioDevices: func(context.Context) ([]recorder.AudioDevice, error) {
		return []recorder.AudioDevice{{ID: "late"}}, nil
	}}
	s.openRecordingAudio()
	s.Close()
	s.recordWorkers.Wait()
	for len(q) > 0 {
		(<-q)()
	}
	if len(s.recording.audioDevices) != 0 {
		t.Fatal("closed shell accepted devices")
	}
}

func TestPreviewRecorderAudio(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, size := range []struct{ w, h int }{{1280, 760}, {1100, 680}} {
			s, _ := fixture(t)
			s.page = "recorder"
			s.prefs.Theme = theme
			s.d.Recorder = &RecorderActions{Supported: true, AudioDevices: func(context.Context) ([]recorder.AudioDevice, error) { return nil, nil }}
			s.recording.audioOpen = true
			s.recording.system = true
			s.recording.mic = true
			s.recording.audioStatus = "检测完成，已收到声音；未保存检测音频"
			s.recording.systemLevel = 0.3
			s.recording.micLevel = 0.7
			tt := ui.NewTester(s.View, size.w, size.h)
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleButton || a.Role == ui.RoleComboBox {
					b := a.Bounds
					if b.W <= 0 || b.H <= 0 || b.X < 0 || b.Y < 0 || b.X+b.W > float32(size.w)+1 || b.Y+b.H > float32(size.h)+1 {
						t.Fatalf("audio control outside viewport: %s %+v", a.Name, b)
					}
				}
			}
			if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" && size.w == 1280 {
				f, err := os.Create(filepath.Join(dir, "recorder-audio-"+theme+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(f, tt.Image())
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					t.Fatal("audio preview save failed")
				}
			}
		}
	}
}
