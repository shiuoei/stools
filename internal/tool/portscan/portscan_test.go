package portscan

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestPlansAndStrictParsing(t *testing.T) {
	for _, tc := range []struct {
		target, ports string
		count         int
		first, last   string
	}{
		{"192.168.1.99/24", "80,22,80,100-101", 1016, "192.168.1.1:22", "192.168.1.254:101"},
		{"192.168.1", "443", 254, "192.168.1.1:443", "192.168.1.254:443"},
		{"10.0.0.0/31", "80", 2, "10.0.0.0:80", "10.0.0.1:80"},
		{"127.0.0.1/32", "1-65535", 65535, "127.0.0.1:1", "127.0.0.1:65535"},
	} {
		o := DefaultOptions()
		o.Target, o.Ports = tc.target, tc.ports
		p, err := Build(o)
		if err != nil {
			t.Fatal(err)
		}
		if p.Count() != tc.count || p.Endpoint(0).String() != tc.first || p.Endpoint(p.Count()-1).String() != tc.last {
			t.Fatalf("bad range %s: %d %s %s", tc.target, p.Count(), p.Endpoint(0), p.Endpoint(p.Count()-1))
		}
	}
	for _, target := range []string{"999.1.1.1", "010.0.0.1", "localhost", "::1", "0.0.0.0", "224.0.0.1", "255.255.255.255", "10.0.0.0/1", "10.0.0.0/16", "10.0.0.0/24abc"} {
		o := DefaultOptions()
		o.Target = target
		if _, err := Build(o); err == nil {
			t.Fatalf("accepted invalid/oversize target %q", target)
		}
	}
	for _, ports := range []string{"", "80abc", "1.5", "0", "65536", "100-10", "1-2-3", "80,,443", "-1", "80,"} {
		if _, err := ParsePorts(ports); err == nil {
			t.Fatalf("accepted invalid ports %q", ports)
		}
	}
	o := DefaultOptions()
	o.Target = "10.0.0.0/20"
	o.Ports = "1-65535"
	if _, err := Build(o); err == nil {
		t.Fatal("task budget not enforced")
	}
	o = DefaultOptions()
	o.Target = "10.0.0"
	o.Start, o.End = 7, 9
	p, err := Build(o)
	if err != nil || p.Hosts() != 3 || p.Endpoint(0).Addr().String() != "10.0.0.7" {
		t.Fatalf("host restriction: %v %v", p, err)
	}
}

type dialFunc func(context.Context, string, string) (net.Conn, error)

func (f dialFunc) DialContext(c context.Context, n, a string) (net.Conn, error) { return f(c, n, a) }

func TestConnectAndReport(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	accepted := make(chan struct{})
	go func() {
		c, err := l.Accept()
		if err == nil {
			c.Close()
		}
		close(accepted)
	}()
	o := DefaultOptions()
	o.Target = "127.0.0.1"
	o.Ports = strings.Split(l.Addr().String(), ":")[1]
	p, err := Build(o)
	if err != nil {
		t.Fatal(err)
	}
	r := (Engine{}).Run(context.Background(), p, nil)
	if r.Err != nil || r.Stats.Counts[Open] != 1 || r.Stats.Completed != 1 {
		t.Fatalf("connect: %+v", r)
	}
	<-accepted
	var b bytes.Buffer
	if err := WriteReport(context.Background(), &b, r, []int{0}, true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(b.String(), "\ufeff") || !strings.Contains(b.String(), "开放") {
		t.Fatal("bad report")
	}
	path := filepath.Join(t.TempDir(), "报告.txt")
	if err := Export(context.Background(), path, r, []int{0}, false); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	if err := Export(context.Background(), path, r, []int{0}, true); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrote export: %v", err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("modified existing file")
	}
}

func TestCancellationDrainsAndBoundsWorkers(t *testing.T) {
	o := DefaultOptions()
	o.Target = "127.0.0.1"
	o.Ports = "1-40"
	o.Concurrency = 3
	o.Rate = 1000
	p, _ := Build(o)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 3)
	var active, peak atomic.Int32
	d := dialFunc(func(ctx context.Context, _, _ string) (net.Conn, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	done := make(chan *Result, 1)
	go func() { done <- (Engine{Dialer: d}).Run(ctx, p, nil) }()
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("workers did not start")
		}
	}
	cancel()
	select {
	case r := <-done:
		if !errors.Is(r.Err, context.Canceled) || r.Stats.Started != r.Stats.Completed || r.Stats.Completed >= r.Stats.Total || r.Stats.Counts[Cancelled] != r.Stats.Completed {
			t.Fatalf("cancel counts: %+v", r.Stats)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation did not release attempts")
	}
	if peak.Load() > 3 || active.Load() != 0 {
		t.Fatal("worker leak or concurrency exceeded")
	}
}

func TestClassificationAndRate(t *testing.T) {
	if classify(context.Background(), syscall.ECONNREFUSED) != Refused || classify(context.Background(), context.DeadlineExceeded) != TimedOut || classify(context.Background(), syscall.ENETUNREACH) != Unreachable {
		t.Fatal("wrong outcome classification")
	}
	o := DefaultOptions()
	o.Target = "127.0.0.1"
	o.Ports = "1-3"
	o.Rate = 20
	p, _ := Build(o)
	var starts []time.Time
	var mu sync.Mutex
	r := (Engine{Dialer: dialFunc(func(context.Context, string, string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		starts = append(starts, time.Now())
		return nil, syscall.ECONNREFUSED
	})}).Run(context.Background(), p, nil)
	if r.Stats.Counts[Refused] != 3 || starts[2].Sub(starts[0]) < 90*time.Millisecond {
		t.Fatal("rapid failures bypassed rate limit")
	}
}

func TestWorkerPanicIsRedactedAndDrained(t *testing.T) {
	o := DefaultOptions()
	o.Target = "127.0.0.1"
	o.Ports = "1-4"
	p, _ := Build(o)
	r := (Engine{Dialer: dialFunc(func(context.Context, string, string) (net.Conn, error) { panic("private endpoint payload") })}).Run(context.Background(), p, nil)
	if r.Err == nil || strings.Contains(r.Err.Error(), "private endpoint payload") || r.Stats.Counts[Failed] == 0 || r.Stats.Started != r.Stats.Completed {
		t.Fatal("panic escaped or workers did not drain")
	}
}
