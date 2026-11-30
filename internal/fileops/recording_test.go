package fileops

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordingSpoolExportAndIdentityCleanup(t *testing.T) {
	r, err := NewRecording()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if err = os.WriteFile(r.Path(), []byte("generated test video"), 0600); err != nil {
		t.Fatal(err)
	}
	r.Seal()
	target := filepath.Join(t.TempDir(), "saved.mp4")
	if err = r.Export(context.Background(), r.Path(), target); err != nil {
		t.Fatal(err)
	}
	if err = r.Export(context.Background(), r.Path(), target); err == nil {
		t.Fatal("existing target overwritten")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "generated test video" {
		t.Fatal("saved recording changed")
	}
	// Content created after the recording's sealed snapshot is not ours to delete.
	newFile := filepath.Join(r.directory, "new.txt")
	if err = os.WriteFile(newFile, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	r.Discard()
	if _, err = os.Stat(r.Path()); !os.IsNotExist(err) {
		t.Fatal("owned recording was not discarded")
	}
	if data, err = os.ReadFile(newFile); err != nil || string(data) != "preserve" {
		t.Fatal("new directory content removed")
	}
	os.Remove(newFile)
	os.Remove(r.directory)
}

func TestRecordingProgressCancellationKeepsOriginalAndAllowsRetry(t *testing.T) {
	r, err := NewRecording()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data := bytes.Repeat([]byte("generated media"), 100000)
	if err = os.WriteFile(r.Path(), data, 0600); err != nil {
		t.Fatal(err)
	}
	r.Seal()
	target := filepath.Join(t.TempDir(), "saved.mp4")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var last int64
	err = r.ExportWithProgress(ctx, r.Path(), target, func(copied, total int64) {
		if total != int64(len(data)) || copied < last || copied > total {
			t.Fatal("invalid progress")
		}
		last = copied
		if copied == total {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal("cancel before commit did not stop export")
	}
	if _, err = os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("canceled export committed a target")
	}
	if got, err := os.ReadFile(r.Path()); err != nil || !bytes.Equal(got, data) {
		t.Fatal("canceled export changed original")
	}
	leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(target), ".stools-export-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatal("canceled export left an owned temporary file")
	}
	last = 0
	if err = r.ExportWithProgress(context.Background(), r.Path(), target, func(copied, total int64) { last = copied }); err != nil || last != int64(len(data)) {
		t.Fatal("retry failed to finish export")
	}
	r.Discard()
}

func TestIncompleteRecordingCanBePreservedWithoutOverwriting(t *testing.T) {
	r, err := NewRecording()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	partial := filepath.Join(r.directory, "owned.partial.mp4")
	if err = os.WriteFile(partial, []byte("unfinished test media"), 0600); err != nil {
		t.Fatal(err)
	}
	r.Track(partial)
	r.Seal()
	target := filepath.Join(t.TempDir(), "preserved.partial.mp4")
	if err = r.Export(context.Background(), partial, target); err != nil {
		t.Fatal(err)
	}
	if err = r.Export(context.Background(), partial, target); err == nil {
		t.Fatal("preservation overwrote existing file")
	}
	r.Discard()
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "unfinished test media" {
		t.Fatal("preserved file lost original bytes")
	}
}

func TestRecordingChangedSourceAndCanceledExportPreserved(t *testing.T) {
	r, err := NewRecording()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err = os.WriteFile(r.Path(), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	r.Seal()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	target := filepath.Join(t.TempDir(), "saved.mp4")
	if r.Export(ctx, r.Path(), target) == nil {
		t.Fatal("canceled export succeeded")
	}
	if _, err = os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("canceled export created target")
	}
	if err = os.WriteFile(r.Path(), []byte("changed after snapshot"), 0600); err != nil {
		t.Fatal(err)
	}
	if r.Export(context.Background(), r.Path(), target) == nil {
		t.Fatal("changed recording was exported")
	}
	r.Discard()
	if data, err := os.ReadFile(r.Path()); err != nil || string(data) != "changed after snapshot" {
		t.Fatal("changed recording was removed")
	}
	os.Remove(r.Path())
	os.Remove(r.directory)
}
