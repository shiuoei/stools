package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotationAndClose(t *testing.T) {
	dir := t.TempDir()
	_, closer, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	w := closer.(*writer)
	payload := []byte(strings.Repeat("x", maxBytes/2))
	for range 5 {
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("after close")); err == nil {
		t.Fatal("write after close")
	}
	for _, name := range []string{"stools.log", "stools.log.1"} {
		stat, err := os.Stat(filepath.Join(dir, name))
		if err != nil || stat.Size() > maxBytes {
			t.Fatalf("log %s: %v %v", name, stat, err)
		}
	}
}
