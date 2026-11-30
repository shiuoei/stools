//go:build windows && amd64

package winrec

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

func TestNativeRecordingQuality60FPSAudioTimeline(t *testing.T) {
	if os.Getenv("STOOLS_RECORDER_SMOKE") != "1" {
		t.Skip("explicit generated 60 fps media test")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializeMedia(); err != nil {
		t.Fatal(err)
	}
	defer procMFShutdown.Call()
	hr, _, _ := roInitialize.Call(1)
	if err := check(hr, "initialize quality test"); err != nil {
		t.Fatal(err)
	}
	defer roUninitialize.Call()
	for _, quality := range []string{"compact", "balanced", "high"} {
		path := filepath.Join(t.TempDir(), quality+".mp4")
		c := recorder.Config{Source: recorder.Source{Kind: "monitor", Handle: 1, Width: 320, Height: 180}, FPS: 60, Quality: quality, Output: path}
		bitrate, err := c.Bitrate()
		if err != nil {
			t.Fatal(err)
		}
		w, err := newWriter(path, 320, 180, true, c.FPS, bitrate)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer w.close(false)
			pixels := make([]byte, 320*180*3/2)
			for i := range 320 * 180 {
				pixels[i] = 16
			}
			for i := 320 * 180; i < len(pixels); i++ {
				pixels[i] = 128
			}
			pcm := make([]byte, 800*4)
			for frame := range 120 {
				for i := range 800 {
					v := int16(5000)
					if (frame*800+i)%96 >= 48 {
						v = -v
					}
					binary.LittleEndian.PutUint16(pcm[i*4:], uint16(v))
					binary.LittleEndian.PutUint16(pcm[i*4+2:], uint16(v))
				}
				stamp := int64(frame) * 10_000_000 / 60
				if err = w.sample(w.video, pixels, stamp, 10_000_000/60); err != nil {
					t.Fatal(err)
				}
				if err = w.sample(w.audio, pcm, stamp, 10_000_000/60); err != nil {
					t.Fatal(err)
				}
			}
			if err = w.close(true); err != nil {
				t.Fatal(err)
			}
		}()
		verifyNativeFrameRate(t, path, 60)
		count, _, videoEnd := decodedTimeline(t, path, false)
		_, _, audioEnd := decodedTimeline(t, path, true)
		if count != 120 || videoEnd < 19_000_000 || videoEnd > 21_000_000 || audioEnd < 19_000_000 || audioEnd > 21_000_000 {
			t.Fatal("60 fps output lost audio/video duration")
		}
	}
}

// Caller owns Media Foundation and the locked COM thread.
func verifyNativeFrameRate(t *testing.T, path string, fps uint32) {
	t.Helper()
	u, _ := windows.UTF16PtrFromString(path)
	var reader uintptr
	hr, _, _ := mfreadwrite.NewProc("MFCreateSourceReaderFromURL").Call(uintptr(unsafe.Pointer(u)), 0, uintptr(unsafe.Pointer(&reader)))
	if err := check(hr, "read frame rate"); err != nil {
		t.Fatal(err)
	}
	defer release(&reader)
	var media uintptr
	if err := check(call(reader, 5, 0xFFFFFFFC, 0, uintptr(unsafe.Pointer(&media))), "read encoded video format"); err != nil {
		t.Fatal(err)
	}
	defer release(&media)
	var ratio uint64
	if err := check(call(media, 8, uintptr(unsafe.Pointer(&mfMTFrameRate)), uintptr(unsafe.Pointer(&ratio))), "read encoded frame rate"); err != nil {
		t.Fatal(err)
	}
	if uint32(ratio) == 0 || uint64(uint32(ratio>>32)) != uint64(fps)*uint64(uint32(ratio)) {
		t.Fatalf("encoded frame rate differs from selected rate: %d/%d, expected %d", uint32(ratio>>32), uint32(ratio), fps)
	}
}
