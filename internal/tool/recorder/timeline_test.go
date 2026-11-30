package recorder

import (
	"testing"
	"time"
)

func TestTimelineExcludesPauseAndResumeSetup(t *testing.T) {
	start := time.Unix(1000, 0)
	var clock Timeline
	clock.Start(start)
	clock.Pause(start.Add(time.Second))
	if clock.Elapsed(start.Add(time.Hour)) != time.Second {
		t.Fatal("paused clock advanced")
	}
	clock.Pause(start.Add(time.Hour))
	clock.Resume(start.Add(5 * time.Second))
	if clock.Elapsed(start.Add(6*time.Second)) != 2*time.Second {
		t.Fatal("pause interval leaked into video time")
	}
	clock.Pause(start.Add(7 * time.Second))
	clock.Resume(start.Add(9 * time.Second))
	if clock.Elapsed(start.Add(10*time.Second)) != 4*time.Second {
		t.Fatal("multiple pauses shifted timeline")
	}
	ch := make(chan bool, 1)
	QueuePause(ch, true)
	QueuePause(ch, false)
	if <-ch {
		t.Fatal("control queue retained obsolete pause")
	}
}
