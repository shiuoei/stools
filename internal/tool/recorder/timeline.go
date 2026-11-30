package recorder

import "time"

// Timeline measures accepted media time, excluding pause and resume setup.
// It is owned by the helper's capture thread and contains no wall-clock dates.
type Timeline struct {
	start, pausedAt time.Time
	excluded        time.Duration
}

func (t *Timeline) Start(now time.Time) { t.start = now; t.pausedAt = time.Time{}; t.excluded = 0 }
func (t *Timeline) Elapsed(now time.Time) time.Duration {
	if t.start.IsZero() {
		return 0
	}
	if !t.pausedAt.IsZero() {
		now = t.pausedAt
	}
	return max(0, now.Sub(t.start)-t.excluded)
}
func (t *Timeline) Pause(now time.Time) {
	if !t.start.IsZero() && t.pausedAt.IsZero() {
		t.pausedAt = now
	}
}
func (t *Timeline) Resume(now time.Time) {
	if !t.pausedAt.IsZero() {
		t.excluded += now.Sub(t.pausedAt)
		t.pausedAt = time.Time{}
	}
}

// QueuePause keeps one latest desired state, so a UI never blocks on capture.
// Callers own a capacity-one channel and never close it while sending.
func QueuePause(ch chan bool, paused bool) {
	select {
	case ch <- paused:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- paused:
	default:
	}
}
