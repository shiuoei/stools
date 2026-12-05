// Package devsync mirrors development sources into an owned build workspace.
package devsync

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var roots = []string{"main.go", "main_e2e.go", "go.mod", "go.sum", "mygo.json", "CHANGELOG.md", "RELEASES.md", "cmd", "internal", "resources"}

// Mirror is owned by one goroutine. Only previously observed source files may
// be removed; generated helpers, MyGo resources and workspace metadata survive.
type Mirror struct {
	root, stage string
	known       map[string][32]byte
}

func New(root, stage string) (*Mirror, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	stage, err = filepath.Abs(stage)
	if err != nil {
		return nil, err
	}
	if root == stage {
		return nil, errors.New("source and workspace must differ")
	}
	for _, dir := range []string{root, stage} {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("source and workspace must be directories")
		}
	}
	workRoot := filepath.Join(root, "build", "releases", "_work")
	rel, err := filepath.Rel(workRoot, stage)
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, errors.New("development workspace must stay inside build/releases/_work")
	}
	if _, err := safeTarget(root, filepath.Join("build", "releases", "_work", rel)); err != nil {
		return nil, err
	}
	m := &Mirror{root: root, stage: stage}
	m.known, err = scan(context.Background(), stage)
	return m, err
}

func generated(rel string) bool {
	return strings.EqualFold(filepath.ToSlash(rel), "resources/windows-amd64/bin/stools-recorder.exe")
}

func scan(ctx context.Context, root string) (map[string][32]byte, error) {
	files := make(map[string][32]byte)
	for _, name := range roots {
		err := filepath.WalkDir(filepath.Join(root, name), func(path string, d fs.DirEntry, err error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if generated(rel) {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return fmt.Errorf("linked source is unsupported: %s", rel)
			}
			if d.IsDir() {
				return nil
			}
			data, err := os.ReadFile(path)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			} // editor atomic save
			if err != nil {
				return err
			}
			files[rel] = sha256.Sum256(data)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

func safeTarget(root, rel string) (string, error) {
	rel = filepath.Clean(rel)
	if !filepath.IsLocal(rel) || rel == "." {
		return "", errors.New("source path escaped workspace")
	}
	path := filepath.Join(root, rel)
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return "", errors.New("workspace path traverses a link")
		}
		if p == root {
			break
		}
		if filepath.Dir(p) == p {
			return "", errors.New("source path escaped workspace")
		}
	}
	return path, nil
}

// Sync propagates additions, atomic saves, renames and deletions without touching
// generated files. Copying is atomic so MyGo never reads a partially written file.
func (m *Mirror) Sync(ctx context.Context) error {
	next, err := scan(ctx, m.root)
	if err != nil {
		return err
	}
	for rel, digest := range next {
		if old, ok := m.known[rel]; ok && old == digest {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		target, err := safeTarget(m.stage, rel)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(m.root, rel))
		if errors.Is(err, fs.ErrNotExist) {
			if old, ok := m.known[rel]; ok {
				next[rel] = old
			} else {
				delete(next, rel)
			}
			continue
		}
		if err != nil {
			return err
		}
		if sha256.Sum256(data) != digest {
			if old, ok := m.known[rel]; ok {
				next[rel] = old
			} else {
				delete(next, rel)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.CreateTemp(filepath.Dir(target), ".stools-sync-")
		if err != nil {
			return err
		}
		tmp := f.Name()
		_, writeErr := f.Write(data)
		closeErr := f.Close()
		if err = errors.Join(writeErr, closeErr); err == nil {
			err = os.Rename(tmp, target)
		}
		if err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	var removed []string
	for rel := range m.known {
		if _, ok := next[rel]; !ok {
			removed = append(removed, rel)
		}
	}
	slices.Sort(removed)
	for _, rel := range removed {
		if err := ctx.Err(); err != nil {
			return err
		}
		target, err := safeTarget(m.stage, rel)
		if err != nil {
			return err
		}
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		// Only remove empty parents; never recursively delete generated content.
		for dir := filepath.Dir(target); dir != m.stage; dir = filepath.Dir(dir) {
			if os.Remove(dir) != nil {
				break
			}
		}
	}
	m.known = next
	return nil
}

func (m *Mirror) Run(ctx context.Context, interval time.Duration) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := m.Sync(ctx); err != nil {
				return err
			}
		}
	}
}
