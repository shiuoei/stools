//go:build windows && amd64

package winrec

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/shiuoei/stools/internal/tool/recorder"
)

// Close without Finalize to model an interrupted writer. No desktop or input
// is read: frames and audio are generated, then complete fragments are decoded.
func TestNativeRecordingFragmentRecovery(t *testing.T) {
	if os.Getenv("STOOLS_RECORDER_SMOKE") != "1" {
		t.Skip("explicit generated fragmented media test")
	}
	t.Run("video", func(t *testing.T) { testFragmentRecovery(t, false) })
	t.Run("audio-video", func(t *testing.T) { testFragmentRecovery(t, true) })
}

func testFragmentRecovery(t *testing.T, audio bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializeMedia(); err != nil {
		t.Fatal(err)
	}
	defer procMFShutdown.Call()
	hr, _, _ := roInitialize.Call(1)
	if err := check(hr, "initialize fragmented test"); err != nil {
		t.Fatal(err)
	}
	defer roUninitialize.Call()
	path := filepath.Join(t.TempDir(), "interrupted.mp4")
	w, err := newContainerWriter(path, 100, 100, audio, 30, 2_000_000, true)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close(false)
	pixels := make([]byte, 15000)
	for i := range 10000 {
		pixels[i] = 16
	}
	for i := 10000; i < len(pixels); i++ {
		pixels[i] = 128
	}
	pcm := make([]byte, 1600*4)
	for frame := range 300 {
		if err = w.sample(w.video, pixels, int64(frame)*10_000_000/30, 10_000_000/30); err != nil {
			t.Fatal(err)
		}
		if audio {
			if err = w.sample(w.audio, pcm, int64(frame)*10_000_000/30, 10_000_000/30); err != nil {
				t.Fatal(err)
			}
		}
		if frame%60 == 59 {
			if err = w.checkpoint(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = w.checkpoint(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	call(w.stream, 16)
	if err = w.close(false); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("interrupted fragmented media bytes=%d", st.Size())
	prefix, err := recorder.RecoverablePrefix(context.Background(), f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	recovered := filepath.Join(t.TempDir(), "recovered.mp4")
	data := make([]byte, prefix)
	if _, err = f.ReadAt(data, 0); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(recovered, data, 0600); err != nil {
		t.Fatal(err)
	}
	verifyDecodedCrop(t, recovered)
	frames, _, end := decodedTimeline(t, recovered, false)
	if frames < 30 || end <= 0 {
		t.Fatal("recovery contained no complete media segment")
	}
	t.Logf("recovered complete fragments: frames=%d duration=%.3fs", frames, float64(end)/10_000_000)
	var event recorder.Event
	recoveryTarget := filepath.Join(t.TempDir(), "verified.mp4")
	if err = Recover(context.Background(), recorder.Config{RecoverSource: path, Output: recoveryTarget}, func(e recorder.Event) { event = e }); err != nil {
		t.Fatal(err)
	}
	if event.State != "completed" || event.Frames < 30 {
		t.Fatal("recovery did not verify media")
	}
}
