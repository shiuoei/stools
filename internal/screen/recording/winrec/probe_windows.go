//go:build windows && amd64

package winrec

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/shiuoei/stools/internal/tool/recorder"
)

// TestAudio captures only when explicitly requested. Samples remain in a bounded
// memory ring, are never played back or saved, and expire with the helper.
func TestAudio(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
	if err := c.ValidateAudio(); err != nil {
		return err
	}
	if !c.SystemAudio && !c.Microphone {
		return errors.New("请先开启需要检测的声音源")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := roInitialize.Call(1)
	if err := check(hr, "无法初始化声音检测"); err != nil {
		return err
	}
	defer roUninitialize.Call()
	clock, err := newClock()
	if err != nil {
		return err
	}
	var system, mic *audioTrack
	var tracks []*audioTrack
	defer func() {
		for _, a := range tracks {
			a.close()
		}
	}()
	for _, option := range []struct {
		enabled, loopback bool
		id                string
		dst               **audioTrack
		volume            *int
	}{
		{c.SystemAudio, true, c.SystemDevice, &system, c.SystemVolume}, {c.Microphone, false, c.MicrophoneDevice, &mic, c.MicrophoneVolume},
	} {
		if !option.enabled {
			continue
		}
		a, err := openAudio(option.loopback, option.id)
		if err != nil {
			return err
		}
		tracks = append(tracks, a)
		a.volume = option.volume
		*option.dst = a
		if err = a.start(); err != nil {
			return err
		}
	}
	origin := clock.now()
	start := time.Now()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	progress := time.NewTicker(100 * time.Millisecond)
	defer progress.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	emit(recorder.Event{State: "testing-audio"})
	for {
		select {
		case <-ctx.Done():
			emit(recorder.Event{State: "tested"})
			return nil
		case <-deadline.C:
			emit(recorder.Event{State: "tested", Elapsed: time.Since(start)})
			return nil
		case <-poll.C:
			consumed := max(0, (clock.now()-origin)*48000/10_000_000-4800)
			for _, a := range tracks {
				if err := a.poll(origin, consumed); err != nil {
					return err
				}
			}
		case <-progress.C:
			e := recorder.Event{State: "testing-audio", Elapsed: time.Since(start)}
			if system != nil {
				e.SystemLevel = system.level()
			}
			if mic != nil {
				e.MicrophoneLevel = mic.level()
			}
			emit(e)
		}
	}
}
