//go:build windows && amd64

package winrec

import (
	"image"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

// Generated events are composed into generated frames; the test never polls
// real input or records the desktop. Verify after actual H.264 decoding.
func TestNativeRecordingEffectsEncoding(t *testing.T) {
	if os.Getenv("STOOLS_RECORDER_SMOKE") != "1" {
		t.Skip("explicit generated-effects test")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializeMedia(); err != nil {
		t.Fatal(err)
	}
	defer procMFShutdown.Call()
	hr, _, _ := roInitialize.Call(1)
	if err := check(hr, "initialize effects test"); err != nil {
		t.Fatal(err)
	}
	defer roUninitialize.Call()
	const width, height = 320, 180
	path := filepath.Join(t.TempDir(), "effects.mp4")
	w, err := newWriter(path, width, height, false, 30, 2_000_000)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close(false)
	base := make([]byte, width*height*3/2)
	for i := range width * height {
		base[i] = 16
	}
	for i := width * height; i < len(base); i++ {
		base[i] = 128
	}
	output := make([]byte, len(base))
	var effects recorder.Effects
	effects.Click(image.Pt(64, 64), false, 0)
	effects.Key(recorder.ModControl, 'C', 0)
	for frame := range 120 {
		copy(output, base)
		effects.Draw(output, width, height, time.Duration(frame)*time.Second/30)
		if err = w.sample(w.video, output, int64(frame)*10_000_000/30, 10_000_000/30); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.close(true); err != nil {
		t.Fatal(err)
	}
	u, _ := windows.UTF16PtrFromString(path)
	var reader uintptr
	hr, _, _ = mfreadwrite.NewProc("MFCreateSourceReaderFromURL").Call(uintptr(unsafe.Pointer(u)), 0, uintptr(unsafe.Pointer(&reader)))
	if err = check(hr, "read effects video"); err != nil {
		t.Fatal(err)
	}
	defer release(&reader)
	media, err := mediaType(attr{key: &mfMTMajorType, guid: &mfMediaTypeVideo}, attr{key: &mfMTSubtype, guid: &mfVideoFormatNV12})
	if err != nil {
		t.Fatal(err)
	}
	defer release(&media)
	const firstVideo = 0xFFFFFFFC
	if err = check(call(reader, 7, firstVideo, 0, media), "decode effects"); err != nil {
		t.Fatal(err)
	}
	var current uintptr
	if err = check(call(reader, 6, firstVideo, uintptr(unsafe.Pointer(&current))), "decoded effects format"); err != nil {
		t.Fatal(err)
	}
	defer release(&current)
	var stride uint32
	if err = check(call(current, 7, uintptr(unsafe.Pointer(&mfMTDefaultStride)), uintptr(unsafe.Pointer(&stride))), "decoded effects stride"); err != nil {
		t.Fatal(err)
	}
	count := 0
	for range 200 {
		var stream, flags uint32
		var stamp int64
		var sample uintptr
		if err = check(call(reader, 9, firstVideo, 0, uintptr(unsafe.Pointer(&stream)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&stamp)), uintptr(unsafe.Pointer(&sample))), "read effects frame"); err != nil {
			t.Fatal(err)
		}
		if sample != 0 {
			count++
			func() {
				defer release(&sample)
				if count != 1 && count != 120 {
					return
				}
				var buffer uintptr
				if err = check(call(sample, 41, uintptr(unsafe.Pointer(&buffer))), "effects frame buffer"); err != nil {
					t.Fatal(err)
				}
				defer release(&buffer)
				var p uintptr
				var length uint32
				if err = check(call(buffer, 3, uintptr(unsafe.Pointer(&p)), 0, uintptr(unsafe.Pointer(&length))), "map effects frame"); err != nil {
					t.Fatal(err)
				}
				defer call(buffer, 4)
				if length < stride*height*3/2 {
					t.Fatal("invalid effects buffer")
				}
				data := unsafe.Slice((*byte)(ptr(p)), int(length))
				peak := byte(0)
				for y := 120; y < 165; y++ {
					for x := 100; x < 220; x++ {
						peak = max(peak, data[y*int(stride)+x])
					}
				}
				if count == 1 {
					if data[64*int(stride)+72] < 30 || peak < 170 {
						t.Fatal("encoded click or shortcut caption missing")
					}
				} else if data[64*int(stride)+72] > 30 || peak > 30 {
					t.Fatal("effects persisted after expiry in encoded video")
				}
			}()
		}
		if flags&2 != 0 {
			break
		}
	}
	if count != 120 {
		t.Fatal("effects video did not decode to end")
	}
}
