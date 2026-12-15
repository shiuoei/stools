package cutoutpack

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const activeFile = "active-" + Version

type Status struct {
	Bundled, Development     bool
	Ready, Backup, Recovered bool
	Copies                   int
	Bytes, Partial           int64
}

func lockRoot(root string) (func(), error) {
	if !filepath.IsAbs(root) || strings.HasPrefix(root, `\\`) {
		return nil, errInvalid
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	if !plainDir(root) {
		return nil, errInvalid
	}
	anchor, e := os.OpenRoot(root)
	if e != nil {
		return nil, e
	}
	f, e := anchor.OpenFile(".component.lock", os.O_RDWR|os.O_CREATE, 0600)
	if e != nil {
		anchor.Close()
		return nil, e
	}
	release := func() { f.Close(); anchor.Close() }
	if !singleLink(f) || lockFile(f) != nil {
		release()
		return nil, ErrBusy
	}
	return release, nil
}

func plainDir(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir() && st.Mode().Type() == os.ModeDir
}
func readSmall(path string) string {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 512 {
		return ""
	}
	f, e := os.Open(path)
	if e != nil {
		return ""
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 513))
	if e != nil || len(b) > 512 {
		return ""
	}
	return string(b)
}
func ownedName(name string) bool {
	s, ok := strings.CutPrefix(name, Version+"-")
	if !ok {
		return false
	}
	n, e := strconv.ParseUint(s, 10, 32)
	return e == nil && strconv.FormatUint(n, 10) == s
}

func activate(root, current, previous string) error {
	if !ownedName(filepath.Base(current)) {
		return errInvalid
	}
	record := filepath.Base(current)
	if previous != "" && previous != current && ownedName(filepath.Base(previous)) {
		record += "\n" + filepath.Base(previous)
	}
	f, e := os.CreateTemp(root, ".activation-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.WriteString(record)
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e != nil || closeErr != nil {
		return errInvalid
	}
	return os.Rename(f.Name(), filepath.Join(root, activeFile))
}

// Old installs have no selection record. Accept them only after full revalidation.
func candidates(root string) (dirs []string, preferred string) {
	if !filepath.IsAbs(root) || !plainDir(root) {
		return nil, ""
	}
	seen := map[string]bool{}
	add := func(name string) {
		if !ownedName(name) || seen[name] {
			return
		}
		seen[name] = true
		dir := filepath.Join(root, name)
		if plainDir(dir) {
			dirs = append(dirs, dir)
		}
	}
	for i, name := range strings.Split(readSmall(filepath.Join(root, activeFile)), "\n") {
		if i == 0 && ownedName(name) {
			preferred = filepath.Join(root, name)
		}
		add(name)
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() {
			add(e.Name())
		}
	}
	return
}

func Find(ctx context.Context, root string) string {
	dirs, _ := candidates(root)
	for _, dir := range dirs {
		if ctx.Err() != nil {
			break
		}
		if release, err := Hold(ctx, dir); err == nil {
			release()
			return dir
		}
	}
	return ""
}

func Inspect(ctx context.Context, root string) Status {
	var st Status
	dirs, preferred := candidates(root)
	st.Copies = len(dirs)
	for _, dir := range dirs {
		if ctx.Err() != nil {
			return st
		}
		for _, a := range []artifact{engine, model} {
			if f, e := os.Lstat(filepath.Join(dir, a.name)); e == nil && f.Mode().IsRegular() {
				st.Bytes += f.Size()
			}
		}
		if release, e := Hold(ctx, dir); e == nil {
			release()
			if !st.Ready {
				st.Ready = true
				st.Recovered = preferred != "" && preferred != dir
			} else {
				st.Backup = true
			}
		}
	}
	for _, a := range []artifact{archive, model} {
		if f, e := os.Lstat(filepath.Join(root, a.partial())); e == nil && f.Mode().IsRegular() {
			st.Partial += f.Size()
		}
	}
	return st
}

func Rollback(ctx context.Context, root string, probe Probe) error {
	release, e := lockRoot(root)
	if e != nil {
		return e
	}
	defer release()
	dirs, _ := candidates(root)
	current := Find(ctx, root)
	for _, dir := range dirs {
		if dir == current {
			continue
		}
		unlock, err := Hold(ctx, dir)
		if err != nil {
			continue
		}
		defer unlock()
		if probe != nil && probe(ctx, dir) != nil {
			return ErrProbe
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return activate(root, dir, current)
	}
	return errInvalid
}

var ErrPreserved = errors.New("已保留已修改、被占用或不属于组件的文件")

// Remove only the two hash-pinned files in each owned directory. Never walk
// arbitrary subtrees. A changed file or unfamiliar entry must survive removal.
func Remove(ctx context.Context, root string) error {
	release, e := lockRoot(root)
	if e != nil {
		return e
	}
	defer release()
	dirs, _ := candidates(root)
	var pending error
	for _, dir := range dirs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		anchor, e := os.OpenRoot(dir)
		if e != nil {
			pending = ErrPreserved
			continue
		}
		for _, a := range []artifact{engine, model} {
			st, e := anchor.Lstat(a.name)
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil || !st.Mode().IsRegular() {
				pending = ErrPreserved
				continue
			}
			f, e := anchor.Open(a.name)
			if e != nil {
				pending = ErrPreserved
				continue
			}
			verified := singleLink(f) && a.verify(ctx, f, io.Discard) == nil
			f.Close()
			now, e := anchor.Lstat(a.name)
			if !verified || e != nil || !os.SameFile(st, now) || anchor.Remove(a.name) != nil {
				pending = ErrPreserved
			}
		}
		anchor.Close()
		if os.Remove(dir) != nil {
			pending = ErrPreserved
		}
	}
	clearPartial(root)
	path := filepath.Join(root, activeFile)
	if record := readSmall(path); record != "" && ownedName(strings.Split(record, "\n")[0]) {
		_ = os.Remove(path)
	}
	return pending
}
