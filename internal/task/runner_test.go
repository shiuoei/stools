package task

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shiuoei/stools/internal/tool"
)

type blockingTool struct{}

func (blockingTool) Info() tool.Info { return tool.Info{ID: "block", Name: "Block"} }
func (blockingTool) Run(ctx context.Context, _ string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func receive(t *testing.T, ch <-chan Result) Result {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop")
		return Result{}
	}
}

func TestCancelBusyAndClose(t *testing.T) {
	r := &Runner{}
	t.Cleanup(func() { r.Close(); r.Wait() })
	ch, err := r.Start(context.Background(), blockingTool{}, "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(context.Background(), blockingTool{}, "", time.Minute); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy: %v", err)
	}
	r.Cancel()
	if got := receive(t, ch); !errors.Is(got.Err, context.Canceled) {
		t.Fatalf("cancel: %v", got.Err)
	}
	ch, err = r.Start(context.Background(), blockingTool{}, "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if got := receive(t, ch); !errors.Is(got.Err, context.Canceled) {
		t.Fatalf("close: %v", got.Err)
	}
	if _, err := r.Start(context.Background(), blockingTool{}, "", time.Minute); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

func TestDeadline(t *testing.T) {
	r := &Runner{}
	t.Cleanup(func() { r.Close(); r.Wait() })
	ch, err := r.Start(context.Background(), blockingTool{}, "", time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if got := receive(t, ch); !errors.Is(got.Err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", got.Err)
	}
}

type panicTool struct{ blockingTool }

func (panicTool) Run(context.Context, string) (string, error) { panic("sensitive input") }

func TestPanicIsContained(t *testing.T) {
	r := &Runner{}
	t.Cleanup(func() { r.Close(); r.Wait() })
	ch, err := r.Start(context.Background(), panicTool{}, "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got := receive(t, ch); got.Err == nil || got.Err.Error() == "sensitive input" {
		t.Fatalf("got %v", got.Err)
	}
}
