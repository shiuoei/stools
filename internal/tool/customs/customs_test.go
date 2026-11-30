package customs

import (
	"context"
	"errors"
	"github.com/shiuoei/stools/internal/pdfcheck"
	"github.com/shiuoei/stools/internal/tabular"
	"github.com/shiuoei/stools/internal/testfixture"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func planFixture(t *testing.T) *Plan {
	t.Helper()
	o := DefaultOptions()
	o.Directory = t.TempDir()
	p, err := Build(tabular.Data{Hash: "synthetic", Cells: []tabular.Cell{{Row: 3, Value: "AB1234567890123456"}, {Row: 4, Value: "CD1234567890123456"}}}, o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type syntheticBrowser struct {
	ready               atomic.Bool
	prepared, navigated atomic.Int32
	dir                 string
	write               bool
}

func (b *syntheticBrowser) Prepare(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.prepared.Add(1)
	b.ready.Store(true)
	return nil
}
func (b *syntheticBrowser) Ready() bool { return b.ready.Load() }
func (b *syntheticBrowser) Navigate(ctx context.Context, address string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.navigated.Add(1)
	if b.write {
		return os.WriteFile(filepath.Join(b.dir, filepath.Base(address)), testfixture.PDF(), 0600)
	}
	b.ready.Store(false)
	return nil
}

func TestKeyboardTrialAndVerifiedDownloads(t *testing.T) {
	p := planFixture(t)
	p.Options.Keyboard = true
	p.Options.SkipExisting = false
	p.Options.IntervalMS = 1000
	p.Hash = p.fingerprint()
	s := NewSnapshot(p)
	c := NewControl()
	b := &syntheticBrowser{dir: p.Options.Directory, write: true}
	events := make(chan Progress, 64)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan Snapshot, 1)
	go func() {
		out, _ := (Engine{Browser: b, Poll: 5 * time.Millisecond, Countdown: -1}).Run(ctx, s, c, func(p Progress) { events <- p })
		done <- out
	}()
	for {
		select {
		case event := <-events:
			if strings.Contains(event.Status, "首条") {
				if !event.Paused || b.navigated.Load() != 1 {
					t.Fatal("trial did not pause before next navigation")
				}
				c.Send(Resume)
				goto resumed
			}
		case <-ctx.Done():
			t.Fatal("first trial did not arrive")
		}
	}
resumed:
	select {
	case out := <-done:
		if out.Records[0].State != Verified || out.Records[1].State != Verified || b.navigated.Load() != 2 || b.prepared.Load() < 2 {
			t.Fatal("downloads were not verified or browser was not prepared")
		}
	case <-ctx.Done():
		t.Fatal("verified download flow did not finish")
	}
}
func TestResumeCurrentWaitRepreparesWithoutRenavigation(t *testing.T) {
	p := planFixture(t)
	p.Items = p.Items[:1]
	p.Options.Keyboard = true
	p.Options.SkipExisting = false
	p.Hash = p.fingerprint()
	c := NewControl()
	b := &syntheticBrowser{dir: p.Options.Directory}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan Snapshot, 1)
	go func() {
		out, _ := (Engine{Browser: b, Poll: 5 * time.Millisecond, Countdown: -1}).Run(ctx, NewSnapshot(p), c, func(event Progress) {
			if strings.Contains(event.Status, "离开前台") {
				c.Send(Resume)
			}
			if strings.Contains(event.Status, "已继续") {
				os.WriteFile(filepath.Join(p.Options.Directory, p.Items[0].ID+".pdf"), testfixture.PDF(), 0600)
			}
		})
		done <- out
	}()
	select {
	case out := <-done:
		if out.Records[0].State != Verified || b.prepared.Load() < 2 || b.navigated.Load() != 1 {
			t.Fatal("resume navigated again or failed to prepare")
		}
	case <-ctx.Done():
		t.Fatal("current download wait did not resume")
	}
}

type blockedBrowser struct{ started, interrupted chan struct{} }

func (*blockedBrowser) Prepare(context.Context) error { return nil }
func (*blockedBrowser) Ready() bool                   { return true }
func (b *blockedBrowser) Navigate(ctx context.Context, _ string) error {
	close(b.started)
	<-ctx.Done()
	close(b.interrupted)
	return ctx.Err()
}
func TestPauseInterruptsNavigationWithoutEndingSession(t *testing.T) {
	p := planFixture(t)
	p.Options.Keyboard = true
	p.Options.SkipExisting = false
	p.Hash = p.fingerprint()
	browser := &blockedBrowser{started: make(chan struct{}), interrupted: make(chan struct{})}
	c := NewControl()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); (Engine{Browser: browser, Countdown: -1}).Run(ctx, NewSnapshot(p), c, nil) }()
	select {
	case <-browser.started:
	case <-time.After(3 * time.Second):
		t.Fatal("navigation did not start")
	}
	c.Send(Pause)
	select {
	case <-browser.interrupted:
	case <-time.After(3 * time.Second):
		t.Fatal("pause did not interrupt navigation")
	}
	select {
	case <-done:
		t.Fatal("pause ended the whole session")
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stop did not release paused session")
	}
}
func TestIdentifierPlans(t *testing.T) {
	o := DefaultOptions()
	d := tabular.Data{Hash: "test", Cells: []tabular.Cell{{Row: 3, Value: "00123456789012345A"}, {Row: 4, Value: "00123456789012345A"}, {Row: 5, Value: "../bad"}, {Row: 6, Value: "123456789012345678", Issue: "numeric risk"}, {Row: 7, Value: "ab1234567890123456"}, {Row: 8, Value: "AB1234567890123456"}}}
	p, err := Build(d, o)
	if err != nil {
		t.Fatal(err)
	}
	if p.Items[0].ID != "00123456789012345A" || len(p.Items[0].Rows) != 2 || p.Duplicates != 1 || len(p.Rejected) != 4 || len(p.Items) != 1 {
		t.Fatalf("plan: %+v", p)
	}
	if !strings.HasSuffix(p.URL(0), "00123456789012345A.pdf") {
		t.Fatal("identifier changed")
	}
	if err = p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.Items[0].ID = "tampered"
	if p.Validate() == nil {
		t.Fatal("ignored changed plan")
	}
}
func TestExplicitSnapshotAndReport(t *testing.T) {
	s := NewSnapshot(planFixture(t))
	s.Records[0].State = Verified
	s.Records[1].State = Waiting
	dir := t.TempDir()
	p := filepath.Join(dir, "task.json")
	if err := Export(context.Background(), p, s, true); err != nil {
		t.Fatal(err)
	}
	restored, err := ReadSnapshot(context.Background(), p)
	if err != nil || restored.Records[0].State != NeedsReview || restored.Records[1].State != NeedsReview {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	if err := Export(context.Background(), p, s, true); !errors.Is(err, os.ErrExist) {
		t.Fatal("overwrote task file")
	}
	csv := filepath.Join(dir, "report.csv")
	if err := Export(context.Background(), csv, s, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(csv)
	if !strings.HasPrefix(string(b), "\ufeff") || !strings.Contains(string(b), s.Records[0].ID) {
		t.Fatal("report lost identifier")
	}
}
func TestManualWaitCancellationAndStaleCommands(t *testing.T) {
	s := NewSnapshot(planFixture(t))
	s.Plan.Options.SkipExisting = false
	s.Plan.Hash = s.Plan.fingerprint()
	c := NewControl()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan Progress, 32)
	done := make(chan Snapshot, 1)
	go func() {
		out, _ := (Engine{Poll: time.Millisecond, Verify: func(context.Context, string, string) (pdfcheck.Evidence, error) {
			return pdfcheck.Evidence{}, errors.New("no file")
		}}).Run(ctx, s, c, func(p Progress) { events <- p })
		done <- out
	}()
	await := func(index int) {
		t.Helper()
		for {
			select {
			case p := <-events:
				if p.Index == index && p.Record != nil && p.Record.State == Waiting {
					return
				}
			case <-time.After(3 * time.Second):
				t.Fatal("manual waiter did not arrive")
			}
		}
	}
	await(0)
	c.SendAt(0, Confirm)
	c.SendAt(0, Confirm)
	await(1)
	c.Send(Pause)
	cancel()
	select {
	case out := <-done:
		if out.Records[0].State != Confirmed || out.Records[1].State.Terminal() {
			t.Fatal("stale confirmation advanced the next item")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("manual pause could not stop")
	}
}

type failedBrowser struct{ navigated bool }

func (*failedBrowser) Prepare(context.Context) error            { return errors.New("foreground denied") }
func (b *failedBrowser) Navigate(context.Context, string) error { b.navigated = true; return nil }
func (*failedBrowser) Ready() bool                              { return false }
func TestFailedFocusNeverTypes(t *testing.T) {
	p := planFixture(t)
	p.Options.Keyboard = true
	p.Options.SkipExisting = false
	p.Hash = p.fingerprint()
	s := NewSnapshot(p)
	c := NewControl()
	ctx, cancel := context.WithCancel(context.Background())
	browser := &failedBrowser{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		(Engine{Browser: browser}).Run(ctx, s, c, func(p Progress) {
			if p.Record != nil && p.Record.State == NeedsReview {
				cancel()
			}
		})
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("focus failure waiter did not stop")
	}
	if browser.navigated {
		t.Fatal("typed after failed foreground preparation")
	}
}
