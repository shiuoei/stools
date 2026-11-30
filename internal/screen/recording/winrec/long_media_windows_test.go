//go:build windows && amd64

package winrec

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Encode generated media faster than wall time, then decode both tracks to EOS.
// This checks the media timeline and final packets, independently of capture.
func TestNativeRecordingLongMedia(t *testing.T) {
	if os.Getenv("STOOLS_RECORDER_SMOKE") != "1" || os.Getenv("STOOLS_RECORDER_SECONDS") == "" {
		t.Skip("explicit generated-media duration test")
	}
	seconds, err := strconv.Atoi(os.Getenv("STOOLS_RECORDER_SECONDS"))
	if err != nil || seconds < 30 || seconds > 600 {
		t.Fatal("invalid generated-media duration")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err = initializeMedia(); err != nil {
		t.Fatal(err)
	}
	defer procMFShutdown.Call()
	hr, _, _ := roInitialize.Call(1)
	if err = check(hr, "initialize generated-media test"); err != nil {
		t.Fatal(err)
	}
	defer roUninitialize.Call()
	path := filepath.Join(t.TempDir(), "generated-timeline.mp4")
	w, err := newWriter(path, 100, 100, true, 30, 2_000_000)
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
	// An exact repeating 440 Hz period; no user audio is opened.
	tone := make([]int16, 1200)
	for i := range tone {
		tone[i] = int16(math.Sin(float64(i)*2*math.Pi*440/48000) * 6000)
	}
	pcm := make([]byte, 1600*4)
	for frame := range seconds * 30 {
		for i := range 1600 {
			v := tone[(frame*1600+i)%len(tone)]
			binary.LittleEndian.PutUint16(pcm[i*4:], uint16(v))
			binary.LittleEndian.PutUint16(pcm[i*4+2:], uint16(v))
		}
		stamp := int64(frame) * 10_000_000 / 30
		if err = w.sample(w.video, pixels, stamp, 10_000_000/30); err != nil {
			t.Fatal(err)
		}
		if err = w.sample(w.audio, pcm, stamp, 10_000_000/30); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.close(true); err != nil {
		t.Fatal(err)
	}
	videoCount, videoStart, videoEnd := decodedTimeline(t, path, false)
	_, audioStart, audioEnd := decodedTimeline(t, path, true)
	expected := int64(seconds) * 10_000_000
	abs := func(v int64) int64 {
		if v < 0 {
			return -v
		}
		return v
	}
	if videoCount != seconds*30 || abs(videoStart) > 1_000_000 || abs(audioStart) > 1_000_000 || abs(videoEnd-expected) > 1_000_000 || abs(audioEnd-expected) > 1_000_000 || abs(audioEnd-videoEnd) > 1_000_000 {
		t.Fatalf("generated timeline mismatch: frames=%d video=[%d,%d] audio=[%d,%d]", videoCount, videoStart, videoEnd, audioStart, audioEnd)
	}
	t.Logf("generated %ds media decoded to EOS: video end %.3fs, audio end %.3fs", seconds, float64(videoEnd)/10_000_000, float64(audioEnd)/10_000_000)
}

func decodedTimeline(t *testing.T, path string, audio bool) (count int, first, last int64) {
	t.Helper()
	proc := mfreadwrite.NewProc("MFCreateSourceReaderFromURL")
	u, _ := windows.UTF16PtrFromString(path)
	var reader uintptr
	hr, _, _ := proc.Call(uintptr(unsafe.Pointer(u)), 0, uintptr(unsafe.Pointer(&reader)))
	if err := check(hr, "open timeline reader"); err != nil {
		t.Fatal(err)
	}
	defer release(&reader)
	stream := uintptr(0xFFFFFFFC)
	major, subtype := &mfMediaTypeVideo, &mfVideoFormatNV12
	if audio {
		stream = 0xFFFFFFFD
		major, subtype = &mfMediaTypeAudio, &mfAudioFormatPCM
	}
	if err := check(call(reader, 4, 0xFFFFFFFE, 0), "disable unused streams"); err != nil {
		t.Fatal(err)
	}
	if err := check(call(reader, 4, stream, 1), "select timeline stream"); err != nil {
		t.Fatal(err)
	}
	media, err := mediaType(attr{key: &mfMTMajorType, guid: major}, attr{key: &mfMTSubtype, guid: subtype})
	if err != nil {
		t.Fatal(err)
	}
	defer release(&media)
	if err = check(call(reader, 7, stream, 0, media), "decode timeline stream"); err != nil {
		t.Fatal(err)
	}
	var previous int64
	for range 100_000 {
		var actual, flags uint32
		var stamp int64
		var sample uintptr
		if err = check(call(reader, 9, stream, 0, uintptr(unsafe.Pointer(&actual)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&stamp)), uintptr(unsafe.Pointer(&sample))), "read timeline sample"); err != nil {
			t.Fatal(err)
		}
		if sample != 0 {
			var duration int64
			err = check(call(sample, 37, uintptr(unsafe.Pointer(&duration))), "read sample duration")
			release(&sample)
			if err != nil || duration <= 0 || count > 0 && stamp < previous {
				t.Fatal("invalid decoded sample timeline")
			}
			if count == 0 {
				first = stamp
			}
			count++
			previous = stamp
			last = stamp + duration
		}
		if flags&2 != 0 {
			if count == 0 {
				t.Fatal("empty timeline")
			}
			return
		}
	}
	t.Fatal("timeline never reached EOS")
	return
}
