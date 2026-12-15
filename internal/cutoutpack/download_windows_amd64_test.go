package cutoutpack

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestResumeAndRestart(t *testing.T) {
	const data = "abcdefghij"
	a := artifact{"fixture", int64(len(data)), fmt.Sprintf("%x", sha256.Sum256([]byte(data)))}
	for _, mode := range []string{"resume", "new", "wrong-tag", "wrong-range", "416", "corrupt", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, a.partial())
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls := requests.Add(1)
				w.Header().Set("ETag", `"v1"`)
				if calls == 1 {
					w.Header().Set("Content-Length", "10")
					fmt.Fprint(w, data[:4])
					return
				}
				if calls == 2 {
					if r.Header.Get("Range") != "bytes=4-" || r.Header.Get("If-Range") != `"v1"` {
						t.Error("incorrect range request")
					}
					w.Header().Set("Content-Range", "bytes 4-9/10")
					switch mode {
					case "new":
						w.Header().Set("ETag", `"v2"`)
						fmt.Fprint(w, data)
						return
					case "wrong-tag":
						w.Header().Set("ETag", `"v2"`)
					case "wrong-range":
						w.Header().Set("Content-Range", "bytes 5-9/10")
					case "416":
						w.WriteHeader(416)
						return
					}
					w.WriteHeader(206)
					if mode == "corrupt" {
						fmt.Fprint(w, "------")
						return
					}
					fmt.Fprint(w, data[4:])
					return
				}
				if r.Header.Get("Range") != "" {
					t.Error("stale range retried")
				}
				fmt.Fprint(w, data)
			}))
			defer server.Close()
			if download(t.Context(), server.Client(), server.URL, root, a, 0, nil) == nil {
				t.Fatal("accepted truncated file")
			}
			if b, _ := os.ReadFile(path); string(b) != data[:4] {
				t.Fatal("missing partial data")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var last int64
			err := download(ctx, server.Client(), server.URL, root, a, 0, func(stage string, n, total int64) {
				if mode == "cancel" {
					cancel()
				}
				if n < last || n > a.size {
					t.Error("invalid progress")
				}
				last = n
			})
			if mode == "corrupt" || mode == "cancel" {
				if err == nil {
					t.Fatal("unexpected success")
				}
				if _, e := os.Lstat(path); !os.IsNotExist(e) {
					t.Fatal("bad partial retained")
				}
				return
			}
			b, e := os.ReadFile(path)
			if err != nil || e != nil || string(b) != data || last != a.size {
				t.Fatal("resume failed", err)
			}
		})
	}
}

func TestPackLockAndRemoval(t *testing.T) {
	root := t.TempDir()
	release, e := lockRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	if _, err := lockRoot(root); err != ErrBusy {
		t.Fatal("second lock acquired")
	}
	release()
	dir := filepath.Join(root, Version+"-1234")
	if os.Mkdir(dir, 0700) != nil {
		t.Fatal("mkdir")
	}
	for _, name := range []string{"model.onnx", "unrelated.txt"} {
		if os.WriteFile(filepath.Join(dir, name), []byte("preserve"), 0600) != nil {
			t.Fatal("write")
		}
	}
	if e = Remove(t.Context(), root); e != ErrPreserved {
		t.Fatal("missing warning", e)
	}
	if files, e := os.ReadDir(dir); e != nil || len(files) != 2 {
		t.Fatal("unowned data changed")
	}
}

func TestPackRecovery(t *testing.T) {
	dir := os.Getenv("STOOLS_CUTOUT_DIR")
	if dir == "" {
		t.Skip("requires prepared pack")
	}
	root := t.TempDir()
	ctx := t.Context()
	first, e := Install(ctx, root, dir+".zip")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Prepare(ctx, root, dir+".zip", nil, func(context.Context, string) error { return errInvalid }); e != ErrProbe || Find(ctx, root) != first {
		t.Fatal("failed probe replaced active pack")
	}
	second, e := Install(ctx, root, dir+".zip")
	if e != nil || Find(ctx, root) != second {
		t.Fatal("new pack not active", e)
	}
	if Rollback(ctx, root, nil) != nil || Find(ctx, root) != first {
		t.Fatal("rollback failed")
	}
	if e = os.WriteFile(filepath.Join(first, "model.onnx"), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	if Find(ctx, root) != second || !Inspect(ctx, root).Recovered {
		t.Fatal("automatic fallback failed")
	}
	if Remove(ctx, root) != ErrPreserved || Find(ctx, root) != "" {
		t.Fatal("remove failed")
	}
}
