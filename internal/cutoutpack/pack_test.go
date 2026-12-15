package cutoutpack

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPackLimitsAndCancellation(t *testing.T) {
	good := []byte("abc")
	a := artifact{"sample", 3, fmt.Sprintf("%x", sha256.Sum256(good))}
	for _, s := range []string{"ab", "abd", "abcd"} {
		if err := a.write(t.Context(), t.TempDir(), bytes.NewReader([]byte(s))); err == nil {
			t.Fatal("bad artifact accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Install(ctx, t.TempDir(), ""); err != context.Canceled {
		t.Fatal("cancellation ignored")
	}
}
func TestPackOnlyWritesPinnedTargets(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "input.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for _, name := range []string{"sample", "LICENSE"} {
		w, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write([]byte("abc")); e != nil {
			t.Fatal(e)
		}
	}
	if z.Close() != nil || f.Close() != nil {
		t.Fatal("zip write failed")
	}
	dest := t.TempDir()
	if err = unpack(t.Context(), dest, path, map[string]artifact{"sample": {"target", 3, fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}}); err != nil {
		t.Fatal(err)
	}
	if files, e := os.ReadDir(dest); e != nil || len(files) != 1 || files[0].Name() != "target" {
		t.Fatal("unexpected file installed")
	}
	if _, err = Install(t.Context(), root, path); err == nil {
		t.Fatal("incomplete pack accepted")
	}
	if files, e := filepath.Glob(filepath.Join(root, ".install-*")); e != nil || len(files) != 0 {
		t.Fatal("staging data left behind")
	}
}

func TestPackOnline(t *testing.T) {
	if os.Getenv("STOOLS_CUTOUT_DOWNLOAD_TEST") != "1" {
		t.Skip("explicit download only")
	}
	dir, err := Install(t.Context(), t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []artifact{engine, model} {
		st, err := os.Stat(filepath.Join(dir, a.name))
		if err != nil || st.Size() != a.size {
			t.Fatal("missing downloaded file")
		}
	}
}
