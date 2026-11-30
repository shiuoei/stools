//go:build windows && amd64

package winrec

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/shiuoei/stools/internal/fileops"
	"github.com/shiuoei/stools/internal/screen/recording"
	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

// This opt-in test records only a window containing generated black and white
// rectangles. It never records the desktop or audio from a user's applications.
func TestNativeRecording(t *testing.T) {
	if os.Getenv("STOOLS_RECORDER_SMOKE") != "1" {
		t.Skip("explicit synthetic-window recording test")
	}
	ready := make(chan win.HWND, 1)
	done := make(chan struct{})
	defer close(done)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		class, _ := windows.UTF16PtrFromString("SToolsRecordingSynthetic")
		paint := windows.NewCallback(func(h win.HWND, msg uint32, w, l uintptr) uintptr {
			if msg == win.WM_PAINT {
				var ps win.PAINTSTRUCT
				dc := win.BeginPaint(h, &ps)
				white, _, _ := windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush").Call(0xFFFFFF)
				black, _, _ := windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush").Call(0)
				full := win.RECT{Right: 320, Bottom: 240}
				inside := win.RECT{Left: 20, Top: 20, Right: 120, Bottom: 120}
				user.NewProc("FillRect").Call(uintptr(dc), uintptr(unsafe.Pointer(&full)), white)
				user.NewProc("FillRect").Call(uintptr(dc), uintptr(unsafe.Pointer(&inside)), black)
				win.DeleteObject(win.HGDIOBJ(white))
				win.DeleteObject(win.HGDIOBJ(black))
				win.EndPaint(h, &ps)
				return 0
			}
			return win.DefWindowProc(h, msg, w, l)
		})
		wc := win.WNDCLASSEX{CbSize: uint32(unsafe.Sizeof(win.WNDCLASSEX{})), LpfnWndProc: paint, LpszClassName: class}
		win.RegisterClassEx(&wc)
		h := win.CreateWindowEx(0, class, nil, win.WS_POPUP|win.WS_VISIBLE, 100, 100, 320, 240, 0, 0, 0, nil)
		if h != 0 {
			win.UpdateWindow(h)
		}
		ready <- h
		defer win.DestroyWindow(h)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				var msg win.MSG
				for win.PeekMessage(&msg, 0, 0, 0, win.PM_REMOVE) {
					win.TranslateMessage(&msg)
					win.DispatchMessage(&msg)
				}
			}
		}
	}()
	h := <-ready
	if h == 0 {
		t.Fatal("cannot create synthetic window")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := roInitialize.Call(1); failed(hr) {
		t.Fatal("WinRT initialization failed")
	}
	defer roUninitialize.Call()
	source, err := WindowSource(uintptr(h))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "controlled.mp4")
	c := recorder.Config{Source: source, Crop: image.Rect(20, 20, 120, 120), FPS: 30, Countdown: 1, Output: path}
	// Verify coordinate metadata without ever reading real input state.
	if _, err = (&inputEffects{config: c}).sourceBounds(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var events []recorder.Event
	err = Run(ctx, c, func(e recorder.Event) {
		events = append(events, e)
		if e.State == "started" {
			time.AfterFunc(1100*time.Millisecond, cancel)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 || events[len(events)-1].State != "completed" {
		t.Fatalf("no completed event: %+v", events)
	}
	last := events[len(events)-1]
	countdownSeen := false
	for _, e := range events {
		if e.State == "countdown" && e.Countdown == 1 {
			countdownSeen = true
		}
		if e.State == "started" && !countdownSeen {
			t.Fatal("recording skipped countdown")
		}
	}
	if last.Width != 100 || last.Height != 100 || last.Frames < 10 {
		t.Fatalf("unexpected result: %+v", last)
	}
	verifyDecodedCrop(t, path)
	// A conflicting final destination must never be truncated.
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = Run(context.Background(), c, func(recorder.Event) {}); err == nil {
		t.Fatal("existing destination accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("existing output changed")
	}
	if helper := os.Getenv("STOOLS_RECORDER_HELPER"); helper != "" {
		duration := 1100 * time.Millisecond
		if raw := os.Getenv("STOOLS_RECORDER_SECONDS"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > 600 {
				t.Fatal("invalid synthetic recording duration")
			}
			duration = time.Duration(n) * time.Second
		}
		spool, err := fileops.NewRecording()
		if err != nil {
			t.Fatal(err)
		}
		defer spool.Close()
		c.Output = spool.Path()
		helperCtx, stop := context.WithTimeout(context.Background(), duration+15*time.Second)
		defer stop()
		var last recorder.Event
		err = (recording.Engine{Executable: helper}).Run(helperCtx, c, func(e recorder.Event) {
			if e.Path != "" {
				spool.Track(e.Path)
			}
			last = e
			if e.State == "started" {
				time.AfterFunc(duration, stop)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if last.State != "completed" {
			t.Fatal("isolated helper did not confirm completion")
		}
		if duration >= time.Second*30 && (last.Elapsed < duration-time.Second || last.Frames < uint64(duration/time.Second)*20 || last.Warning != "") {
			t.Fatal("extended synthetic recording ended early or dropped excessive frames")
		}
		if duration >= time.Second*30 {
			t.Logf("synthetic capture: elapsed=%s frames=%d skipped=%d", last.Elapsed.Round(time.Millisecond), last.Frames, last.Dropped)
		}
		spool.Seal()
		target := filepath.Join(t.TempDir(), "saved-after-stop.mp4")
		if err = spool.Export(context.Background(), c.Output, target); err != nil {
			t.Fatal(err)
		}
		verifyDecodedCrop(t, target)
		if duration >= time.Second*30 {
			if err = initializeMedia(); err != nil {
				t.Fatal(err)
			}
			count, _, end := decodedTimeline(t, target, false)
			procMFShutdown.Call()
			if count != int(last.Frames) || end < int64((duration-300*time.Millisecond)/100) || end > int64((duration+300*time.Millisecond)/100) {
				t.Fatal("captured video timeline differs from wall time")
			}
		}
		spool.Discard()
		if _, err = os.Stat(c.Output); !os.IsNotExist(err) {
			t.Fatal("saved recording left its owned spool behind")
		}
		// Exercise 60 fps in the real supervised capture process as well.
		pauseRequests := make(chan bool, 1)
		pauseCtx, stopPause := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopPause()
		c.Output = filepath.Join(t.TempDir(), "pause-resume.mp4")
		c.Fragmented = true
		c.Countdown = 0
		wallStart := time.Now()
		var frozen time.Duration
		var frozenFrames uint64
		pauseSeen, resumeSeen := false, false
		err = (recording.Engine{Executable: helper}).RunControlled(pauseCtx, c, pauseRequests, func(e recorder.Event) {
			last = e
			switch e.State {
			case "started":
				time.AfterFunc(500*time.Millisecond, func() { recorder.QueuePause(pauseRequests, true) })
			case "paused":
				if !pauseSeen {
					pauseSeen = true
					frozen = e.Elapsed
					frozenFrames = e.Frames
					time.AfterFunc(700*time.Millisecond, func() { recorder.QueuePause(pauseRequests, false) })
				} else if e.Elapsed != frozen || e.Frames != frozenFrames {
					t.Error("paused capture advanced")
				}
			case "resumed":
				resumeSeen = true
				time.AfterFunc(500*time.Millisecond, stopPause)
			}
		})
		if err != nil || !pauseSeen || !resumeSeen || last.State != "completed" || last.Elapsed > 1400*time.Millisecond || time.Since(wallStart) < 1600*time.Millisecond {
			t.Fatalf("pause/resume capture failed: %v", err)
		}
		if err = initializeMedia(); err != nil {
			t.Fatal(err)
		}
		_, _, pauseEnd := decodedTimeline(t, c.Output, false)
		procMFShutdown.Call()
		if pauseEnd < 8_000_000 || pauseEnd > 15_000_000 {
			t.Fatal("pause interval appeared in output")
		}
		t.Logf("pause excluded: wall=%s media=%s", time.Since(wallStart).Round(time.Millisecond), last.Elapsed.Round(time.Millisecond))
		// Exercise 60 fps in the real supervised capture process as well.
		c.Output = filepath.Join(t.TempDir(), "sixty-fps.mp4")
		c.FPS = 60
		c.Quality = "high"
		c.Countdown = 0
		sixtyDuration := 1100 * time.Millisecond
		if duration >= 30*time.Second {
			sixtyDuration = min(duration, 30*time.Second)
		}
		sixtyCtx, stopSixty := context.WithTimeout(context.Background(), sixtyDuration+10*time.Second)
		defer stopSixty()
		err = (recording.Engine{Executable: helper}).Run(sixtyCtx, c, func(e recorder.Event) {
			last = e
			if e.State == "started" {
				time.AfterFunc(sixtyDuration, stopSixty)
			}
		})
		if err != nil || last.State != "completed" || last.Frames < uint64(sixtyDuration/time.Second)*50 || last.Warning != "" {
			t.Fatalf("60 fps capture failed: %v", err)
		}
		if err = initializeMedia(); err != nil {
			t.Fatal(err)
		}
		// A busy encoder deliberately leaves time gaps; MP4 may then report
		// a lower average rate. The no-drop case must retain exactly 60 fps.
		if last.Dropped == 0 {
			verifyNativeFrameRate(t, c.Output, 60)
		}
		count, _, end := decodedTimeline(t, c.Output, false)
		procMFShutdown.Call()
		if count != int(last.Frames) || end < int64((sixtyDuration-300*time.Millisecond)/100) || end > int64((sixtyDuration+300*time.Millisecond)/100) {
			t.Fatal("60 fps capture changed playback speed")
		}
		t.Logf("60 fps capture: frames=%d duration=%s skipped=%d", last.Frames, last.Elapsed.Round(time.Millisecond), last.Dropped)
		// Minimization interrupts capture, but finalized decodable frames can
		// still be saved, with a warning rather than a false normal completion.
		testAbruptRecordingRecovery(t, helper, c)
		c.Output = filepath.Join(t.TempDir(), "interrupted.mp4")
		interruptedCtx, stopInterrupted := context.WithTimeout(context.Background(), 8*time.Second)
		defer stopInterrupted()
		err = (recording.Engine{Executable: helper}).Run(interruptedCtx, c, func(e recorder.Event) {
			last = e
			if e.State == "started" {
				time.AfterFunc(500*time.Millisecond, func() { win.ShowWindow(h, win.SW_MINIMIZE) })
			}
		})
		if err != nil || last.State != "completed" || last.Warning == "" {
			t.Fatalf("interrupted recording not recovered: %v", err)
		}
		verifyDecodedCrop(t, c.Output)
	}
}

func verifyDecodedCrop(t *testing.T, path string) {
	t.Helper()
	const firstVideo = 0xFFFFFFFC
	if err := initializeMedia(); err != nil {
		t.Fatal(err)
	}
	defer procMFShutdown.Call()
	proc := mfreadwrite.NewProc("MFCreateSourceReaderFromURL")
	u, _ := windows.UTF16PtrFromString(path)
	var reader uintptr
	hr, _, _ := proc.Call(uintptr(unsafe.Pointer(u)), 0, uintptr(unsafe.Pointer(&reader)))
	if err := check(hr, "read recorded video"); err != nil {
		t.Fatal(err)
	}
	defer release(&reader)
	in, err := mediaType(attr{key: &mfMTMajorType, guid: &mfMediaTypeVideo}, attr{key: &mfMTSubtype, guid: &mfVideoFormatNV12})
	if err != nil {
		t.Fatal(err)
	}
	defer release(&in)
	if err = check(call(reader, 7, firstVideo, 0, in), "decode H.264"); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		var actual, flags uint32
		var stamp int64
		var sample uintptr
		if err = check(call(reader, 9, firstVideo, 0, uintptr(unsafe.Pointer(&actual)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&stamp)), uintptr(unsafe.Pointer(&sample))), "read decoded sample"); err != nil {
			t.Fatal(err)
		}
		if sample == 0 {
			continue
		}
		defer release(&sample)
		var buffer uintptr
		if err = check(call(sample, 41, uintptr(unsafe.Pointer(&buffer))), "read decoded buffer"); err != nil {
			t.Fatal(err)
		}
		defer release(&buffer)
		var p uintptr
		var length uint32
		if err = check(call(buffer, 3, uintptr(unsafe.Pointer(&p)), 0, uintptr(unsafe.Pointer(&length))), "map decoded frame"); err != nil {
			t.Fatal(err)
		}
		defer call(buffer, 4)
		if length < 15000 {
			t.Fatal("decoded frame too small")
		}
		data := unsafe.Slice((*byte)(ptr(p)), int(length))
		var media uintptr
		if e := check(call(reader, 6, firstVideo, uintptr(unsafe.Pointer(&media))), "decoded format"); e != nil {
			t.Fatal(e)
		}
		defer release(&media)
		var stride uint32
		if e := check(call(media, 7, uintptr(unsafe.Pointer(&mfMTDefaultStride)), uintptr(unsafe.Pointer(&stride))), "decoded stride"); e != nil {
			t.Fatal(e)
		}
		// The crop is black; the white area outside it must not appear.
		for _, i := range []int{50*int(stride) + 50, 20*int(stride) + 20, 80*int(stride) + 80} {
			if data[i] > 40 {
				t.Fatalf("crop contains unexpected luma %d at %d", data[i], i)
			}
		}
		return
	}
	t.Fatal("video has no decodable frames")
}
