package directory

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func put(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func splitPlan(t *testing.T, dir string, n int, move bool) *Plan {
	t.Helper()
	p, err := BuildSplit(context.Background(), dir, Options{PerFolder: n, Move: move}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSplitNaturalOrderAndNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"文件10.txt", "文件2.txt", "文件1.txt"} {
		put(t, dir, name, name)
	}
	put(t, dir, "nested/untouched.txt", "keep")
	p := splitPlan(t, dir, 2, false)
	if p.Files() != 3 || p.Groups() != 2 || p.Dirs() != 1 || p.Row(0).Name != "文件1.txt" || p.Row(1).Name != "文件2.txt" || p.Row(2).Target != filepath.Join("part_002", "文件10.txt") {
		t.Fatalf("wrong plan: %+v", p)
	}
	// Create a conflict after preview: execution must still never replace it.
	put(t, dir, "part_001/文件2.txt", "existing")
	r, err := ExecuteSplit(context.Background(), p, nil)
	if err != nil || r.Success != 2 || r.Skipped != 1 || r.Failed != 0 || r.CreatedDirs != 1 {
		t.Fatalf("result %+v %v", r, err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "part_001/文件2.txt"))
	if string(data) != "existing" {
		t.Fatal("overwrote a target created after preview")
	}
	if _, err := os.Stat(filepath.Join(dir, "nested/untouched.txt")); err != nil {
		t.Fatal("traversed a subdirectory")
	}
	for _, name := range []string{"文件1.txt", "文件2.txt", "文件10.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal("copy removed a source")
		}
	}
}

func TestMoveAndStaleFileIdentity(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a.txt", "a")
	p := splitPlan(t, dir, 1, true)
	r, err := ExecuteSplit(context.Background(), p, nil)
	if err != nil || r.Success != 1 {
		t.Fatalf("move %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("move left the source")
	}
	data, _ := os.ReadFile(filepath.Join(dir, "part_001/a.txt"))
	if string(data) != "a" {
		t.Fatal("move content changed")
	}
	put(t, dir, "b.txt", "before")
	p = splitPlan(t, dir, 1, false)
	put(t, dir, "b.txt", "changed after preview")
	r, err = ExecuteSplit(context.Background(), p, nil)
	if err != nil || r.Failed != 1 || r.Success != 0 {
		t.Fatalf("stale source accepted %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "part_001/b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("copied a stale source")
	}
}

func TestMoveConflictAfterPreviewKeepsBothFiles(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a.txt", "source")
	p := splitPlan(t, dir, 1, true)
	put(t, dir, "part_001/a.txt", "target")
	r, err := ExecuteSplit(context.Background(), p, nil)
	if err != nil || r.Skipped != 1 || r.Success != 0 {
		t.Fatalf("move conflict %+v %v", r, err)
	}
	for name, want := range map[string]string{"a.txt": "source", "part_001/a.txt": "target"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != want {
			t.Fatal("move conflict changed a file")
		}
	}
}

func TestMoveShortNameAndGroupBoundary(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a", "short")
	p := splitPlan(t, dir, 200, true)
	if r, err := ExecuteSplit(context.Background(), p, nil); err != nil || r.Success != 1 {
		t.Fatalf("short name move %+v %v", r, err)
	}
	for i := range 201 {
		put(t, dir, fmt.Sprintf("photo%03d.jpg", i), "x")
	}
	p = splitPlan(t, dir, 200, false)
	if p.Files() != 201 || p.Groups() != 2 || filepath.Dir(p.Row(199).Target) != "part_001" || filepath.Dir(p.Row(200).Target) != "part_002" {
		t.Fatal("200/201 grouping boundary")
	}
}

type refusingRecycler struct{ calls int }

func (r *refusingRecycler) Trash(context.Context, string) error {
	r.calls++
	return errors.New("cannot recycle")
}
func (*refusingRecycler) Close() error { return nil }

func TestRecycleFailureStopsWithoutPermanentFallback(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt"} {
		put(t, dir, name, "keep")
	}
	p, err := BuildClear(context.Background(), dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	recycler := &refusingRecycler{}
	r, err := ExecuteClear(context.Background(), p, nil, recycler, nil)
	if err == nil || recycler.calls != 1 || r.Failed != 1 || r.Unprocessed != 1 {
		t.Fatalf("recycle failure %+v %v", r, err)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "keep" {
			t.Fatal("recycle failure deleted a source")
		}
	}
}

func TestCopyCancellationRemovesOnlyOwnIncompleteFile(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "large.bin", strings.Repeat("x", 1<<20))
	p := splitPlan(t, dir, 1, false)
	ctx, cancel := context.WithCancel(context.Background())
	r, err := ExecuteSplit(ctx, p, func(p Progress) {
		if p.Bytes > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || !r.Cancelled || r.Success != 0 || r.Unprocessed != 1 {
		t.Fatalf("cancel %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "part_001/large.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left a partial copy")
	}
	data, _ := os.ReadFile(filepath.Join(dir, "large.bin"))
	if len(data) != 1<<20 {
		t.Fatal("cancellation damaged the source")
	}
}

func TestClearPlanPreservesNewFilesAndRoot(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "old.txt", "old")
	put(t, dir, "sub/old.txt", "old")
	p, err := BuildClear(context.Background(), dir, nil, nil)
	if err != nil || p.Files() != 2 || p.Dirs() != 1 {
		t.Fatalf("clear preview %v", err)
	}
	put(t, dir, "sub/new.txt", "new")
	r, err := ExecuteClear(context.Background(), p, nil, nil, nil)
	if err != nil || r.RemovedFiles != 2 || r.RemovedDirs != 0 || r.Failed != 1 {
		t.Fatalf("clear result %+v %v", r, err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("deleted the root")
	}
	data, _ := os.ReadFile(filepath.Join(dir, "sub/new.txt"))
	if string(data) != "new" {
		t.Fatal("deleted an unpreviewed new file")
	}
}

func TestClearGuardAndChangedRoot(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "protected/keep.txt", "keep")
	if err := ClearGuard(dir, []string{filepath.Join(dir, "protected")}); err == nil {
		t.Fatal("allowed clearing an ancestor of protected data")
	}
	if _, err := BuildClear(context.Background(), filepath.VolumeName(dir)+string(filepath.Separator), nil, nil); err == nil {
		t.Fatal("allowed volume root")
	}
	if home, err := os.UserHomeDir(); err == nil {
		if err := ClearGuard(home, nil); err == nil {
			t.Fatal("allowed home root")
		}
	}
	p := splitPlan(t, dir, 2, false)
	old := dir + "-moved"
	if err := os.Rename(dir, old); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(dir); _ = os.Rename(old, dir) })
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ExecuteSplit(context.Background(), p, nil); err == nil {
		t.Fatal("accepted a replaced root")
	}
}

func TestExportPlanAfterMoveAndCSV(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"中文,清单.txt", ".env", "archive.tar.gz", "=1+1.txt"} {
		put(t, dir, name, "x")
	}
	p := splitPlan(t, dir, 2, true)
	if _, err := ExecuteSplit(context.Background(), p, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "清单.csv")
	count, err := Export(context.Background(), p, path, ExportOptions{IncludeExt: false, ExcelSafe: true})
	if err != nil || count != 4 {
		t.Fatalf("export %d %v", count, err)
	}
	data, _ := os.ReadFile(path)
	if !bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) || !bytes.Contains(data, []byte("\r\n")) {
		t.Fatal("CSV encoding")
	}
	rows, err := csv.NewReader(bytes.NewReader(data[3:])).ReadAll()
	if err != nil || rows[0][0] != "文件名" {
		t.Fatal("CSV structure")
	}
	var names []string
	for _, row := range rows[1:] {
		names = append(names, row[0])
	}
	for _, name := range []string{"中文,清单", ".env", "archive.tar", "'=1+1"} {
		if !slices.Contains(names, name) {
			t.Fatalf("missing %q in %+v", name, names)
		}
	}
	if _, err := Export(context.Background(), p, path, ExportOptions{}); err == nil {
		t.Fatal("silently overwrote an existing export")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled := filepath.Join(dir, "cancelled.csv")
	if _, err := Export(ctx, p, cancelled, ExportOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored export cancellation")
	}
	if _, err := os.Stat(cancelled); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left cancelled export")
	}
}

func TestLinksAndInvalidParameters(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	for _, n := range []int{0, -1, 1_000_001} {
		if _, err := BuildSplit(context.Background(), dir, Options{PerFolder: n}, nil); err == nil {
			t.Fatal("invalid group size")
		}
	}
	put(t, outside, "keep.txt", "outside")
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Skip("symlink unavailable")
	}
	p, err := BuildClear(context.Background(), dir, nil, nil)
	if err != nil || p.Ignored() != 1 || p.Files() != 0 {
		t.Fatalf("link preview %+v %v", p, err)
	}
	if _, err := ExecuteClear(context.Background(), p, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.txt")); err != nil {
		t.Fatal("followed a link outside the root")
	}
	for _, n := range []int{0, -1, 1_000_001} {
		if _, err := BuildSplit(context.Background(), dir, Options{PerFolder: n}, nil); err == nil {
			t.Fatal("invalid group size")
		}
	}
}
