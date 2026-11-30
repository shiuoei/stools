package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestExportVisibilityAndCancellation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.csv")
	ctx, cancel := context.WithCancel(context.Background())
	err := WriteExclusive(ctx, path, func(w io.Writer) error {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("incomplete export was visible at destination")
		}
		io.WriteString(w, "partial")
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatal("cancelled export left temporary files")
	}
	if err := WriteExclusive(context.Background(), path, func(w io.Writer) error { _, err := io.WriteString(w, "complete"); return err }); err != nil {
		t.Fatal(err)
	}
	if err := WriteExclusive(context.Background(), path, func(w io.Writer) error { _, err := io.WriteString(w, "replacement"); return err }); !errors.Is(err, os.ErrExist) {
		t.Fatalf("overwrite guard: %v", err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "complete" {
		t.Fatal("existing output changed")
	}
}
