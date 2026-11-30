package recording

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shiuoei/stools/internal/tool/recorder"
)

// Re-exec this test binary as a pipe-only helper. No native capture, files or
// desktop access are involved in these protocol/exit supervision tests.
func TestMain(m *testing.M) {
	if mode := os.Getenv("STOOLS_RECORDING_PROTOCOL_TEST"); mode != "" {
		request, err := recorder.ReadMessage(os.Stdin)
		if err != nil || request.Config == nil {
			os.Exit(2)
		}
		emit := func(state string) {
			_ = recorder.WriteMessage(os.Stdout, recorder.Message{Event: &recorder.Event{State: state, Path: request.Config.Output}})
		}
		switch mode {
		case "pause":
			emit("started")
			for _, item := range []struct{ command, state string }{{"pause", "paused"}, {"resume", "resuming"}, {"stop", "finalizing"}} {
				m, err := recorder.ReadMessage(os.Stdin)
				if err != nil || m.Command != item.command {
					os.Exit(2)
				}
				emit(item.state)
				if item.command == "resume" {
					emit("resumed")
				}
			}
			emit("completed")
			os.Exit(0)
		case "audio", "audio-invalid":
			if request.Command != "test-audio" || request.Config.MicrophoneDevice != "chosen-mic" {
				os.Exit(2)
			}
			if mode == "audio-invalid" {
				emit("completed")
				os.Exit(0)
			}
			_ = recorder.WriteMessage(os.Stdout, recorder.Message{Event: &recorder.Event{State: "testing-audio", MicrophoneLevel: 0.5}})
			stop, err := recorder.ReadMessage(os.Stdin)
			if err != nil || stop.Command != "stop" {
				os.Exit(2)
			}
			_ = recorder.WriteMessage(os.Stdout, recorder.Message{Event: &recorder.Event{State: "tested"}})
			os.Exit(0)
		case "eof":
			os.Exit(0)
		case "premature":
			emit("completed")
			os.Exit(0)
		case "truncated":
			os.Stdout.Write([]byte{9, 0, 0, 0, '{'})
			os.Exit(0)
		case "graceful":
			emit("prepared")
			emit("started")
			stop, err := recorder.ReadMessage(os.Stdin)
			if err != nil || stop.Command != "stop" {
				os.Exit(2)
			}
			emit("finalizing")
			emit("completed")
			os.Exit(0)
		}
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func TestHelperPauseResumeAndStopProtocol(t *testing.T) {
	t.Setenv("STOOLS_RECORDING_PROTOCOL_TEST", "pause")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	requests := make(chan bool, 1)
	var last string
	c := recorder.Config{Source: recorder.Source{Kind: "monitor", Handle: 1, Width: 64, Height: 64}, FPS: 30, Output: filepath.Join(t.TempDir(), "unused.mp4")}
	err = (Engine{Executable: exe}).RunControlled(ctx, c, requests, func(e recorder.Event) {
		last = e.State
		switch e.State {
		case "started":
			requests <- true
		case "paused":
			requests <- false
		case "resumed":
			cancel()
		}
	})
	if err != nil || last != "completed" {
		t.Fatalf("controlled stop failed: %v", err)
	}
}

func TestAudioHelperUsesSelectedDeviceAndStops(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"audio", "audio-invalid"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("STOOLS_RECORDING_PROTOCOL_TEST", mode)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var last recorder.Event
			err := (Engine{Executable: exe}).TestAudio(ctx, recorder.Config{Microphone: true, MicrophoneDevice: "chosen-mic"}, func(e recorder.Event) {
				last = e
				if e.State == "testing-audio" {
					cancel()
				}
			})
			if mode == "audio" && (err != nil || last.State != "tested") {
				t.Fatalf("audio test stop failed: %v", err)
			}
			if mode == "audio-invalid" && err == nil {
				t.Fatal("accepted recording state as audio test result")
			}
		})
	}
}

func TestHelperRequiresConfirmedCompletion(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"eof", "premature", "truncated", "graceful"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("STOOLS_RECORDING_PROTOCOL_TEST", mode)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c := recorder.Config{Source: recorder.Source{Kind: "monitor", Handle: 1, Width: 64, Height: 64}, FPS: 30, Output: filepath.Join(t.TempDir(), "unused.mp4")}
			var last recorder.Event
			err := (Engine{Executable: exe}).Run(ctx, c, func(e recorder.Event) {
				last = e
				if e.State == "started" {
					cancel()
				}
			})
			if mode == "graceful" {
				if err != nil || last.State != "completed" {
					t.Fatalf("graceful stop not confirmed: %v", err)
				}
			} else if err == nil {
				t.Fatal("incomplete or malformed exit was accepted")
			}
		})
	}
}
