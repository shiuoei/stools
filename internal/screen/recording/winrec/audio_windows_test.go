//go:build windows && amd64

package winrec

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/shiuoei/stools/internal/screen/recording"
	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

func TestAudioMixLimitsAndTimeline(t *testing.T) {
	a := &audioTrack{pcm: make([]int16, audioCapacity*2), tags: make([]int64, audioCapacity)}
	b := &audioTrack{pcm: make([]int16, audioCapacity*2), tags: make([]int64, audioCapacity)}
	for _, v := range []*audioTrack{a, b} {
		v.tags[10] = 11
		v.pcm[20] = 30000
		v.pcm[21] = -30000
	}
	buf := make([]byte, 8)
	mixAudio([]*audioTrack{a, b}, 10, 2, buf)
	if int16(binary.LittleEndian.Uint16(buf)) != 32767 || int16(binary.LittleEndian.Uint16(buf[2:])) != -32768 {
		t.Fatal("mix did not limit clipping")
	}
	if binary.LittleEndian.Uint32(buf[4:]) != 0 {
		t.Fatal("missing samples were not silence")
	}
	if err := a.accept(0, audioCapacity+1, 2, 100, 100, 0); err == nil {
		t.Fatal("accepted unbounded audio")
	}
	if err := a.accept(0, 10, 4, 100, 100, 0); err == nil {
		t.Fatal("accepted invalid audio timestamp")
	}
}

func TestAudioTrackVolumesApplyBeforeMixAndMeter(t *testing.T) {
	quiet, loud, mute := 50, 200, 0
	a := &audioTrack{pcm: make([]int16, audioCapacity*2), tags: make([]int64, audioCapacity), volume: &quiet}
	b := &audioTrack{pcm: make([]int16, audioCapacity*2), tags: make([]int64, audioCapacity), volume: &loud}
	a.tags[0], b.tags[0] = 1, 1
	a.pcm[0], a.pcm[1] = 10000, -10000
	b.pcm[0], b.pcm[1] = 4000, -4000
	buf := make([]byte, 4)
	mixAudio([]*audioTrack{a, b}, 0, 1, buf)
	if int16(binary.LittleEndian.Uint16(buf)) != 13000 || int16(binary.LittleEndian.Uint16(buf[2:])) != -13000 {
		t.Fatal("track volume applied after mixing")
	}
	a.volume, b.volume = &mute, &mute
	mixAudio([]*audioTrack{a, b}, 0, 1, buf)
	if binary.LittleEndian.Uint32(buf) != 0 {
		t.Fatal("zero percent failed to mute")
	}
	a.volume = &quiet
	a.peak = 16384
	if a.level() != 0.25 {
		t.Fatal("meter ignored volume")
	}
	a.volume = &loud
	a.peak = 32768
	if a.level() != 1 {
		t.Fatal("meter exceeded clipping range")
	}
}

func TestAudioTimelineAcrossFourHours(t *testing.T) {
	a := &audioTrack{pcm: make([]int16, audioCapacity*2), tags: make([]int64, audioCapacity)}
	const origin int64 = 10_000_000
	data := make([]int16, 960)
	for i := range data {
		data[i] = int16(i%300 + 100)
	}
	buf := make([]byte, 480*4)
	// At each simulated second, cross ring wrap boundaries and preserve sample
	// positions at large timestamps without allocating by recording duration.
	for second := int64(0); second <= 4*60*60; second++ {
		from := second*48000 + 23990
		qpc := origin + (from*10_000_000+47999)/48000
		if err := a.accept(uintptr(unsafe.Pointer(&data[0])), 480, 0, qpc, origin, from); err != nil {
			t.Fatal(err)
		}
		mixAudio([]*audioTrack{a}, from, 480, buf)
		for i, v := range data {
			if int16(binary.LittleEndian.Uint16(buf[i*2:])) != v {
				t.Fatal("long timeline shifted audio samples")
			}
		}
		mixAudio([]*audioTrack{a}, from+480, 1, buf[:4])
		if binary.LittleEndian.Uint32(buf) != 0 {
			t.Fatal("stale ring sample leaked into gap")
		}
	}
	if a.level() <= 0 || a.level() != 0 {
		t.Fatal("peak meter did not reset")
	}
}

func TestNativeRecordingAudioDevices(t *testing.T) {
	if os.Getenv("STOOLS_RECORDER_SMOKE") != "1" {
		t.Skip("explicit read-only endpoint test")
	}
	rows, err := AudioDevices(context.Background())
	if err != nil {
		t.Fatal("cannot enumerate endpoint metadata")
	}
	for _, d := range rows {
		if d.ID == "" || d.Name == "" {
			t.Fatal("incomplete endpoint metadata")
		}
	}
	// A deliberately nonexistent endpoint must fail before starting capture.
	if helper := os.Getenv("STOOLS_RECORDER_HELPER"); helper != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = (recording.Engine{Executable: helper}).TestAudio(ctx, recorder.Config{Microphone: true, MicrophoneDevice: "stools-test-nonexistent-endpoint"}, func(e recorder.Event) {
			if e.State == "testing-audio" {
				t.Error("invalid endpoint started capture")
			}
		})
		if err == nil {
			t.Fatal("missing endpoint silently fell back to default")
		}
	}
}

func TestNativeRecordingAudioEncoding(t *testing.T) {
	if os.Getenv("STOOLS_RECORDER_SMOKE") != "1" {
		t.Skip("explicit generated-audio test")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializeMedia(); err != nil {
		t.Fatal(err)
	}
	defer procMFShutdown.Call()
	hr, _, _ := roInitialize.Call(1)
	if err := check(hr, "WinRT"); err != nil {
		t.Fatal(err)
	}
	defer roUninitialize.Call()
	path := filepath.Join(t.TempDir(), "tone.mp4")
	w, err := newWriter(path, 100, 100, true, 30, 2_000_000)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close(false)
	pix := make([]byte, 15000)
	for i := range 10000 {
		pix[i] = 16
	}
	for i := 10000; i < len(pix); i++ {
		pix[i] = 128
	}
	pcm := make([]byte, 1600*4)
	for frame := range 30 {
		for i := range 1600 {
			v := int16(math.Sin(float64(frame*1600+i)*2*math.Pi*440/48000) * 6000)
			binary.LittleEndian.PutUint16(pcm[i*4:], uint16(v))
			binary.LittleEndian.PutUint16(pcm[i*4+2:], uint16(v))
		}
		timestamp := int64(frame) * 10_000_000 / 30
		if err = w.sample(w.video, pix, timestamp, 10_000_000/30); err != nil {
			t.Fatal(err)
		}
		if err = w.sample(w.audio, pcm, timestamp, 10_000_000/30); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.close(true); err != nil {
		t.Fatal(err)
	}
	verifyDecodedCrop(t, path)
	proc := mfreadwrite.NewProc("MFCreateSourceReaderFromURL")
	u, _ := windows.UTF16PtrFromString(path)
	var reader uintptr
	hr, _, _ = proc.Call(uintptr(unsafe.Pointer(u)), 0, uintptr(unsafe.Pointer(&reader)))
	if err = check(hr, "audio source reader"); err != nil {
		t.Fatal(err)
	}
	defer release(&reader)
	out, err := mediaType(attr{key: &mfMTMajorType, guid: &mfMediaTypeAudio}, attr{key: &mfMTSubtype, guid: &mfAudioFormatPCM})
	if err != nil {
		t.Fatal(err)
	}
	defer release(&out)
	const firstAudio = 0xFFFFFFFD
	if err = check(call(reader, 7, firstAudio, 0, out), "decode AAC"); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		var actual, flags uint32
		var stamp int64
		var sample uintptr
		if err = check(call(reader, 9, firstAudio, 0, uintptr(unsafe.Pointer(&actual)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&stamp)), uintptr(unsafe.Pointer(&sample))), "read AAC sample"); err != nil {
			t.Fatal(err)
		}
		if sample != 0 {
			release(&sample)
			return
		}
	}
	t.Fatal("no decodable AAC samples")
}
