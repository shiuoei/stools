//go:build windows && amd64

package winrec

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/shiuoei/stools/internal/screen/recording"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

// The caller supplies only the self-generated black/white test window. Kill
// exactly this test-owned helper, then recover its on-disk completed fragments.
func testAbruptRecordingRecovery(t *testing.T, helper string, c recorder.Config) {
	t.Helper()
	c.Fragmented = true
	c.FPS = 30
	c.Countdown = 0
	c.Output = filepath.Join(t.TempDir(), "unfinished.mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, helper)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Stderr = io.Discard
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	if err = recorder.WriteMessage(input, recorder.Message{Command: "prepare", Config: &c}); err != nil {
		t.Fatal(err)
	}
	partial := ""
	for {
		message, e := recorder.ReadMessage(output)
		if e != nil || message.Event == nil {
			t.Fatal("test-owned capture ended before controlled crash")
		}
		event := message.Event
		if event.Path != "" {
			partial = event.Path
		}
		if event.State == "failed" {
			t.Fatal("fragment capture failed before crash")
		}
		if event.State == "recording" && event.Elapsed >= 5*time.Second {
			break
		}
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	original, err := os.ReadFile(partial)
	if err != nil {
		t.Fatal(err)
	}
	recovered := filepath.Join(t.TempDir(), "recovered.mp4")
	recoverCtx, stop := context.WithTimeout(context.Background(), 12*time.Second)
	defer stop()
	var last recorder.Event
	err = (recording.Engine{Executable: helper}).Recover(recoverCtx, recorder.Config{RecoverSource: partial, Output: recovered}, func(e recorder.Event) { last = e })
	if err != nil || last.State != "completed" || last.Frames < 30 {
		t.Fatalf("killed helper recovery failed: %v", err)
	}
	after, err := os.ReadFile(partial)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("recovery modified original")
	}
	verifyDecodedCrop(t, recovered)
	t.Logf("forced helper exit recovered: frames=%d duration=%s", last.Frames, last.Elapsed.Round(time.Millisecond))
}
