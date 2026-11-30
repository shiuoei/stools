//go:build windows && amd64

package winrec

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/shiuoei/stools/internal/fileops"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

// Run owns all capture and writer COM objects on one MTA thread. Cancel asks
// for graceful stop: the writer is finalized before Completed is published.
func Run(ctx context.Context, c recorder.Config, emit func(recorder.Event)) (err error) {
	return RunControlled(ctx, c, nil, emit)
}

func RunControlled(ctx context.Context, c recorder.Config, requests <-chan bool, emit func(recorder.Event)) (err error) {
	if err = c.Validate(); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restoreDPI, err := physicalDPI()
	if err != nil {
		return err
	}
	defer restoreDPI()
	if err = initializeMedia(); err != nil {
		return err
	}
	defer procMFShutdown.Call()
	hr, _, _ := roInitialize.Call(1)
	if err = check(hr, "无法初始化录制线程"); err != nil {
		return err
	}
	defer roUninitialize.Call()
	x, err := newCapture(c)
	if err != nil {
		return err
	}
	defer func() { x.close() }()
	input := inputEffects{config: c, excludePID: uint32(os.Getppid())}
	if c.ClickEffects || c.KeyEffects {
		if _, err = input.sourceBounds(); err != nil {
			return err
		}
	}
	root, err := os.OpenRoot(filepath.Dir(c.Output))
	if err != nil {
		return errors.New("无法打开输出目录")
	}
	defer root.Close()
	bitrate, err := c.Bitrate()
	if err != nil {
		return err
	}
	reserve := uint64(max(64<<20, bitrate*60/8+16<<20))
	if err = checkStorage(filepath.Dir(c.Output), reserve); err != nil {
		return err
	}
	if _, err = root.Lstat(filepath.Base(c.Output)); !os.IsNotExist(err) {
		return errors.New("输出文件已存在或无法检查，请选择其他名称")
	}
	clock, err := newClock()
	if err != nil {
		return err
	}
	var tracks []*audioTrack
	defer func() {
		for _, a := range tracks {
			a.close()
		}
	}()
	openTracks := func() error {
		for _, o := range []struct {
			enabled, loopback bool
			id                string
			volume            *int
		}{{c.SystemAudio, true, c.SystemDevice, c.SystemVolume}, {c.Microphone, false, c.MicrophoneDevice, c.MicrophoneVolume}} {
			if o.enabled {
				a, e := openAudio(o.loopback, o.id)
				if e != nil {
					return e
				}
				tracks = append(tracks, a)
				a.volume = o.volume
				if o.loopback {
					c.SystemDevice = a.deviceID
				} else {
					c.MicrophoneDevice = a.deviceID
				}
			}
		}
		return nil
	}
	if err = openTracks(); err != nil {
		return err
	}
	emit(recorder.Event{State: "prepared", Width: x.r.Dx(), Height: x.r.Dy()})
	for remaining := c.Countdown; remaining > 0; remaining-- {
		emit(recorder.Event{State: "countdown", Countdown: remaining})
		t := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			t.Stop()
			emit(recorder.Event{State: "canceled"})
			return nil
		case <-t.C:
		}
	}
	if ctx.Err() != nil {
		emit(recorder.Event{State: "canceled"})
		return nil
	}
	// MF creates this random file exclusively. It never opens the user's final
	// destination for writing; commit is relative to the retained directory.
	name := ".stools-recording-" + rand.Text() + ".partial.mp4"
	partial := filepath.Join(filepath.Dir(c.Output), name)
	emit(recorder.Event{State: "starting", Path: partial})
	w, err := newContainerWriter(partial, x.r.Dx(), x.r.Dy(), len(tracks) > 0, c.FPS, bitrate, c.Fragmented)
	if err != nil {
		return err
	}
	defer w.close(false)
	if err = x.start(); err != nil {
		return err
	}
	for _, a := range tracks {
		if err = a.start(); err != nil {
			return err
		}
	}
	ready, started, paused, resuming := false, false, false, false
	firstDeadline := time.NewTimer(5 * time.Second)
	defer firstDeadline.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	progress := time.NewTicker(200 * time.Millisecond)
	defer progress.Stop()
	var timeline recorder.Timeline
	var frames, dropped, scheduled uint64
	var origin, audioConsumed int64
	pcm := make([]byte, 480*4)
	writeAudio := func(to int64) error {
		for audioConsumed < to {
			n := int(min(480, to-audioConsumed))
			mixAudio(tracks, audioConsumed, n, pcm)
			if e := w.sample(w.audio, pcm[:n*4], audioConsumed*10_000_000/48000, int64(n)*10_000_000/48000); e != nil {
				return e
			}
			audioConsumed += int64(n)
		}
		return nil
	}
	nv12 := make([]byte, x.r.Dx()*x.r.Dy()*3/2)
	var next time.Duration
	var lastCheckpoint time.Duration
	recording := true
	for recording {
		select {
		case <-ctx.Done():
			recording = false
		case wantPause, ok := <-requests:
			if !ok {
				requests = nil
				continue
			}
			if !started {
				continue
			}
			if wantPause && ready && !paused {
				timeline.Pause(time.Now())
				elapsed := timeline.Elapsed(time.Now())
				for _, a := range tracks {
					if e := a.poll(origin, audioConsumed); err == nil {
						err = e
					}
				}
				if err == nil && len(tracks) > 0 {
					err = writeAudio(int64(elapsed) * 48000 / int64(time.Second))
				}
				if err == nil {
					err = w.checkpoint()
				}
				x.close()
				for _, a := range tracks {
					a.close()
				}
				tracks = nil
				input.state = recorder.Effects{}
				input.down = [256]bool{}
				input.initialized = false
				if err != nil {
					recording = false
					continue
				}
				paused = true
				ready = false
				poll.Stop()
				emit(recorder.Event{State: "paused", Elapsed: elapsed, Frames: frames, Dropped: dropped})
			} else if !wantPause && paused && !resuming {
				candidate, e := newCapture(c)
				if e != nil {
					err = e
					recording = false
					continue
				}
				x = candidate
				if err = openTracks(); err == nil {
					err = x.start()
				}
				if err == nil {
					for _, a := range tracks {
						if err = a.start(); err != nil {
							break
						}
					}
				}
				if err != nil {
					recording = false
					continue
				}
				resuming = true
				firstDeadline.Reset(5 * time.Second)
				poll.Reset(5 * time.Millisecond)
				emit(recorder.Event{State: "resuming", Elapsed: timeline.Elapsed(time.Now()), Frames: frames, Dropped: dropped})
			}
		case <-firstDeadline.C:
			if !ready {
				err = errors.New("采集未返回首帧，已停止")
				recording = false
			}
		case <-progress.C:
			if paused && !resuming {
				emit(recorder.Event{State: "paused", Elapsed: timeline.Elapsed(time.Now()), Frames: frames, Dropped: dropped})
				continue
			}
			if e := checkStorage(filepath.Dir(c.Output), 64<<20); e != nil {
				err = e
				recording = false
			}
			if c.Source.Kind == "window" {
				if e := validateWindow(c.Source); e != nil {
					err = e
					recording = false
				}
			} else if e := validateMonitor(c.Source); e != nil {
				err = e
				recording = false
			}
			if ready {
				elapsed := timeline.Elapsed(time.Now())
				if c.Fragmented && elapsed-lastCheckpoint >= 2*time.Second {
					if err = w.checkpoint(); err != nil {
						recording = false
						continue
					}
					lastCheckpoint = elapsed
				}
				emit(recorder.Event{State: "recording", Elapsed: timeline.Elapsed(time.Now()), Frames: frames, Dropped: dropped})
			}
		case <-poll.C:
			if ctx.Err() != nil {
				recording = false
				continue
			}
			if ready {
				if err = input.poll(timeline.Elapsed(time.Now()), x.r); err != nil {
					recording = false
					continue
				}
			}
			if ready && len(tracks) > 0 {
				for _, a := range tracks {
					if err = a.poll(origin, audioConsumed); err != nil {
						break
					}
				}
				if err == nil {
					err = writeAudio(max(0, (clock.now()-origin)*48000/10_000_000-2400))
				}
				if err != nil {
					recording = false
					continue
				}
			}
			if ready && timeline.Elapsed(time.Now()) < next {
				continue
			}
			var got bool
			got, err = x.next()
			if err != nil {
				recording = false
				continue
			}
			if !ready {
				if !got {
					continue
				}
				ready = true
				if !started {
					timeline.Start(time.Now())
					started = true
				} else {
					timeline.Resume(time.Now())
				}
				origin = clock.now() - int64(timeline.Elapsed(time.Now())/100)
				firstDeadline.Stop()
				if resuming {
					paused = false
					resuming = false
					emit(recorder.Event{State: "resumed", Elapsed: timeline.Elapsed(time.Now()), Frames: frames, Dropped: dropped})
				} else {
					emit(recorder.Event{State: "started", Width: x.r.Dx(), Height: x.r.Dy()})
				}
			}
			elapsed := timeline.Elapsed(time.Now())
			// Retain real elapsed time when encoding falls behind; never turn
			// a slow capture into a sped-up output by counting frames alone.
			index := max(scheduled, uint64(elapsed*time.Duration(c.FPS)/time.Second))
			if index > scheduled {
				dropped += index - scheduled
			}
			// Keep timestamps on the selected frame grid. Wall time chooses the
			// slot, so a late encoder leaves a gap instead of speeding up video.
			pts := int64(index) * 10_000_000 / int64(c.FPS)
			duration := int64(index+1)*10_000_000/int64(c.FPS) - pts
			bgraToNV12(nv12, x.pixels, x.r.Dx(), x.r.Dy())
			input.state.Draw(nv12, x.r.Dx(), x.r.Dy(), elapsed)
			if err = w.sample(w.video, nv12, pts, duration); err != nil {
				recording = false
				continue
			}
			frames++
			scheduled = index + 1
			next = time.Duration(index+1) * time.Second / time.Duration(c.FPS)
		}
	}
	elapsed := time.Duration(0)
	if started {
		elapsed = timeline.Elapsed(time.Now())
	}
	if ready && len(tracks) > 0 {
		for _, a := range tracks {
			if e := a.poll(origin, audioConsumed); err == nil {
				err = e
			}
			a.close()
		}
		if err == nil {
			err = writeAudio(int64(elapsed) * 48000 / int64(time.Second))
		}
	}
	x.close()
	emit(recorder.Event{State: "finalizing", Elapsed: elapsed, Frames: frames, Path: partial})
	// Preserve an already recorded segment after capture/device interruption.
	// A failed finalization or decode must still fail; it is never success.
	recordErr := err
	finishErr := w.close(started)
	err = finishErr
	if !started {
		emit(recorder.Event{State: "canceled", Path: partial})
		return errors.Join(recordErr, err)
	}
	if err != nil {
		return err
	}
	if err = verifyVideo(partial, x.r.Dx(), x.r.Dy()); err != nil {
		return err
	}
	f, e := root.OpenFile(name, os.O_RDWR, 0)
	if e != nil {
		return errors.New("无法核验录制文件")
	}
	st, e := f.Stat()
	if e == nil {
		e = f.Sync()
	}
	f.Close()
	if e != nil || st.Size() < 32 {
		return errors.New("录制文件不完整")
	}
	if e = fileops.MoveNoReplace(context.Background(), root, name, filepath.Base(c.Output), st); e != nil {
		return errors.New("视频已封装，但无法提交文件名；请保留临时视频")
	}
	var warning string
	if recordErr != nil {
		warning = recordErr.Error()
	}
	emit(recorder.Event{State: "completed", Elapsed: elapsed, Frames: frames, Dropped: dropped, Width: x.r.Dx(), Height: x.r.Dy(), Path: c.Output, Warning: warning})
	return nil
}
