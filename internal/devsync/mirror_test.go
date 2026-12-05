package devsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func put(t *testing.T, root, rel, value string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (string, string, *Mirror) {
	t.Helper()
	root := t.TempDir()
	stage := filepath.Join(root, "build", "releases", "_work", "source-test")
	put(t, stage, "main.go", "old")
	m, err := New(root, stage)
	if err != nil {
		t.Fatal(err)
	}
	return root, stage, m
}

func TestMirrorAtomicEditsRenameDeleteAndGeneratedFiles(t *testing.T) {
	root, stage, m := fixture(t)
	put(t, root, "main.go", "initial")
	put(t, root, "internal/tool/tool.go", "tool")
	put(t, root, "resources/icon.png", "icon")
	put(t, root, "resources/windows-amd64/bin/stools-recorder.exe", "old helper")
	put(t, stage, "resources/windows-amd64/bin/stools-recorder.exe", "fresh helper")
	put(t, stage, ".mygo/dev/app.exe", "running app")
	if err := m.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	put(t, root, "main.go.tmp", "updated")
	if err := os.Rename(filepath.Join(root, "main.go.tmp"), filepath.Join(root, "main.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "internal/tool/tool.go"), filepath.Join(root, "internal/tool/renamed.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "resources/icon.png")); err != nil {
		t.Fatal(err)
	}
	put(t, root, "build/releases/_tmp/ignored.go", "generated")
	if err := m.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"main.go": "updated", "internal/tool/renamed.go": "tool", "resources/windows-amd64/bin/stools-recorder.exe": "fresh helper", ".mygo/dev/app.exe": "running app"} {
		got, err := os.ReadFile(filepath.Join(stage, rel))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", rel, got, err)
		}
	}
	for _, rel := range []string{"internal/tool/tool.go", "resources/icon.png", "main.go.tmp", "build/releases/_tmp/ignored.go"} {
		if _, err := os.Stat(filepath.Join(stage, rel)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected mirrored file %s", rel)
		}
	}
}

func TestRunUpdatesUntilCanceled(t *testing.T) {
	root, stage, m := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- m.Run(ctx, time.Millisecond) }()
	put(t, root, "main.go", "live")
	deadline := time.After(3 * time.Second)
	for {
		data, _ := os.ReadFile(filepath.Join(stage, "main.go"))
		if string(data) == "live" {
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatal("live edit was not synchronized")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("mirror did not stop")
	}
}

func TestRejectsOutsideStageAndPathTraversal(t *testing.T) {
	root, _, _ := fixture(t)
	if _, err := New(root, t.TempDir()); err == nil {
		t.Fatal("outside workspace accepted")
	}
	for _, rel := range []string{"../other", `..\other`, "nested/../../other", "."} {
		if _, err := safeTarget(root, rel); err == nil && (rel != `..\other` || filepath.Separator == '\\') {
			t.Fatalf("path traversal accepted: %s", rel)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, m := fixture(t)
	if err := m.Sync(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
