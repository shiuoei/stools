package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Recording is one user-started recording's private spool. Names and identities
// remain in memory; no history or recovery manifest is created.
type Recording struct {
	mu            sync.Mutex
	directory     string
	directoryInfo os.FileInfo
	root          *os.Root
	names         map[string]os.FileInfo
	sealed        bool
}

func NewRecording() (*Recording, error) {
	dir, err := os.MkdirTemp("", "stools-recording-")
	if err != nil {
		return nil, errors.New("无法创建本次录制的临时目录")
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		os.Remove(dir)
		return nil, errors.New("无法保留录制临时目录")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		r.Close()
		os.Remove(dir)
		return nil, errors.New("无法核验录制临时目录")
	}
	return &Recording{directory: dir, directoryInfo: info, root: r, names: map[string]os.FileInfo{"recording.mp4": nil}}, nil
}

func (r *Recording) Path() string { return filepath.Join(r.directory, "recording.mp4") }

func (r *Recording) Track(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil || r.sealed || filepath.Clean(filepath.Dir(path)) != filepath.Clean(r.directory) {
		return
	}
	name := filepath.Base(path)
	if _, known := r.names[name]; !known {
		r.names[name] = nil
	}
}

// Seal is called only after the helper has exited, so later file replacement,
// edits or newly created directory entries cannot become discard candidates.
func (r *Recording) Seal() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil || r.sealed {
		return
	}
	r.sealed = true
	for name := range r.names {
		st, err := r.root.Lstat(name)
		if err == nil && st.Mode().IsRegular() {
			r.names[name] = st
		}
	}
}

func (r *Recording) Export(ctx context.Context, source, target string) error {
	return r.ExportWithProgress(ctx, source, target, nil)
}

// ExportWithProgress reports copied bytes, not commit success. The last 100%
// notification still precedes syncing, identity checks and no-replace commit.
// Callbacks run on the caller's worker and must not reenter Recording methods.
func (r *Recording) ExportWithProgress(ctx context.Context, source, target string, progress func(int64, int64)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil || filepath.Clean(filepath.Dir(source)) != filepath.Clean(r.directory) {
		return errors.New("本次录像已不可用")
	}
	name := filepath.Base(source)
	expected := r.names[name]
	if expected == nil {
		return errors.New("录像尚未完成，无法保存")
	}
	f, err := r.root.Open(name)
	if err != nil {
		return errors.New("无法打开本次录像")
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !sameRecordingFile(expected, before) {
		return errors.New("录像文件已变化，保存已停止")
	}
	var copied int64
	last := time.Now()
	if progress != nil {
		progress(0, before.Size())
	}
	return WriteExclusive(ctx, target, func(w io.Writer) error {
		// A later-growing source must never turn this immutable export into
		// an unbounded copy. The final identity/size check rejects any change.
		reader := io.LimitedReader{R: f, N: before.Size()}
		buf := make([]byte, 256<<10)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := reader.Read(buf)
			if n > 0 {
				written, e := w.Write(buf[:n])
				if e != nil {
					return e
				}
				if written != n {
					return io.ErrShortWrite
				}
				copied += int64(written)
				if progress != nil && (copied == before.Size() || time.Since(last) >= 100*time.Millisecond) {
					progress(copied, before.Size())
					last = time.Now()
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return errors.New("读取录像失败")
			}
		}
		after, err := f.Stat()
		if err != nil || !sameRecordingFile(before, after) || copied != before.Size() {
			return errors.New("保存期间录像发生变化")
		}
		return nil
	})
}

func sameRecordingFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// Discard removes only tracked, sealed, unchanged files. It never recursively
// removes a directory; new or changed content is preserved.
func (r *Recording) Discard() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root == nil {
		return
	}
	for name, expected := range r.names {
		st, err := r.root.Lstat(name)
		if err == nil && sameRecordingFile(expected, st) {
			_ = r.root.Remove(name)
		}
	}
	r.root.Close()
	r.root = nil
	r.removeEmptyDirectory()
}

// Close releases handles while preserving unsaved data on forced shutdown.
func (r *Recording) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.root != nil {
		r.root.Close()
		r.root = nil
	}
	r.removeEmptyDirectory()
}

func (r *Recording) removeEmptyDirectory() {
	if st, err := os.Lstat(r.directory); err == nil && st.IsDir() && os.SameFile(r.directoryInfo, st) {
		_ = os.Remove(r.directory)
	}
}
