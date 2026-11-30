package directory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/shiuoei/stools/internal/fileops"
)

type Result struct {
	Rows                                               []Row
	Success, Skipped, Failed, Unprocessed, CreatedDirs int
	RemovedFiles, RemovedDirs                          int
	Bytes                                              int64
	Cancelled                                          bool
}

func (r Result) Summary() string {
	prefix := "处理完成"
	if r.Cancelled {
		prefix = "已取消"
	} else if r.Failed > 0 {
		prefix = "部分处理失败"
	} else if r.Unprocessed > 0 {
		prefix = "部分处理完成"
	} else if r.Skipped > 0 {
		prefix = "处理完成（含跳过）"
	}
	return fmt.Sprintf("%s · 成功 %d · 跳过 %d · 失败 %d · 未执行 %d", prefix, r.Success, r.Skipped, r.Failed, r.Unprocessed)
}

// Recycler is an OS adapter, owned by one worker for one clear operation.
type Recycler interface {
	Trash(context.Context, string) error
	Close() error
}

func initialResult(p *Plan) Result {
	r := Result{Rows: make([]Row, p.Count())}
	for i := range p.items {
		r.Rows[i] = p.items[i].row
		r.Rows[i].Status = "未执行"
	}
	return r
}

func finishResult(r Result) Result {
	for _, row := range r.Rows {
		if row.Status == "未执行" {
			r.Unprocessed++
		}
	}
	return r
}

func parentsSafe(root *os.Root, name string) error {
	for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
		st, err := root.Lstat(parent)
		if err != nil || !st.IsDir() || isLink(st) {
			return errors.New("父目录不可用或已变为链接")
		}
	}
	return nil
}

func ExecuteSplit(ctx context.Context, p *Plan, progress func(Progress)) (Result, error) {
	r := initialResult(p)
	if p.clear {
		return finishResult(r), errors.New("不是文件分组计划")
	}
	root, err := p.open()
	if err != nil {
		return finishResult(r), err
	}
	defer root.Close()
	created := map[string]bool{}
	for i, it := range p.items {
		if err := ctx.Err(); err != nil {
			r.Cancelled = true
			return finishResult(r), err
		}
		row := &r.Rows[i]
		if it.row.Status == "跳过" {
			row.Status = "跳过"
			r.Skipped++
			continue
		}
		err := unchanged(root, it)
		group := filepath.Dir(it.row.Target)
		if err == nil {
			e := root.Mkdir(group, 0o755)
			if e == nil {
				created[group] = true
			} else if !errors.Is(e, os.ErrExist) {
				err = e
			}
		}
		r.CreatedDirs = len(created)
		if err == nil {
			err = parentsSafe(root, it.row.Target)
		}
		if err == nil {
			if p.options.Move {
				err = fileops.MoveNoReplace(ctx, root, it.row.Name, it.row.Target, it.info)
			} else {
				err = copyExclusive(ctx, root, it, func(n int64) {
					if progress != nil {
						progress(Progress{Stage: "复制文件", Done: i, Total: p.Count(), Bytes: r.Bytes + n})
					}
				})
			}
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				r.Cancelled = true
				r.CreatedDirs = len(created)
				return finishResult(r), err
			}
			if errors.Is(err, os.ErrExist) {
				row.Status, row.Detail = "跳过", "目标已存在，不覆盖"
				r.Skipped++
			} else {
				row.Status, row.Detail = "失败", err.Error()
				r.Failed++
			}
		} else {
			row.Status, row.Detail = "成功", ""
			r.Success++
			r.Bytes += it.info.Size()
		}
		if progress != nil {
			progress(Progress{Stage: "文件分组", Done: i + 1, Total: p.Count(), Bytes: r.Bytes})
		}
	}
	r.CreatedDirs = len(created)
	return finishResult(r), nil
}

func removeOwned(root *os.Root, path string, owned os.FileInfo) {
	if owned == nil {
		return
	}
	if st, err := root.Lstat(path); err == nil && os.SameFile(st, owned) {
		_ = root.Remove(path)
	}
}

func copyExclusive(ctx context.Context, root *os.Root, it item, progress func(int64)) (err error) {
	src, err := root.Open(it.row.Name)
	if err != nil {
		return err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil || !os.SameFile(it.info, st) || st.Size() != it.info.Size() || !st.ModTime().Equal(it.info.ModTime()) {
		return errors.New("源文件已经变化")
	}
	dst, err := root.OpenFile(it.row.Target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, it.info.Mode().Perm())
	if err != nil {
		return err
	}
	owned, err := dst.Stat()
	if err != nil {
		dst.Close()
		return err
	}
	complete := false
	defer func() {
		_ = dst.Close()
		if !complete {
			removeOwned(root, it.row.Target, owned)
		}
	}()
	buffer := make([]byte, 256<<10)
	var copied int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := src.Read(buffer)
		if n > 0 {
			written, writeErr := dst.Write(buffer[:n])
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
			copied += int64(n)
			if progress != nil {
				progress(copied)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err := unchanged(root, it); err != nil {
		return err
	}
	if copied != it.info.Size() {
		return errors.New("文件长度已变化")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	complete = true
	return nil
}

func ExecuteClear(ctx context.Context, p *Plan, protected []string, recycler Recycler, progress func(Progress)) (Result, error) {
	r := initialResult(p)
	if !p.clear {
		return finishResult(r), errors.New("不是清空目录计划")
	}
	if err := ClearGuard(p.dir, protected); err != nil {
		return finishResult(r), err
	}
	root, err := p.open()
	if err != nil {
		return finishResult(r), err
	}
	defer root.Close()
	for i, it := range p.items {
		if err := ctx.Err(); err != nil {
			r.Cancelled = true
			return finishResult(r), err
		}
		row := &r.Rows[i]
		if it.row.Status == "跳过" {
			row.Status = "跳过"
			r.Skipped++
			continue
		}
		err := parentsSafe(root, it.row.Name)
		if err == nil {
			err = unchanged(root, it)
		}
		if err == nil && recycler != nil && it.info.Mode().IsRegular() {
			path := filepath.Join(p.dir, it.row.Name)
			actual, e := filepath.EvalSymlinks(path)
			if e != nil || !samePath(actual, path) || !within(p.dir, actual) {
				err = errors.New("文件路径边界已变化")
			} else {
				err = recycler.Trash(ctx, actual)
				if err != nil {
					if errors.Is(err, context.Canceled) {
						r.Cancelled = true
						return finishResult(r), err
					}
					row.Status, row.Detail = "失败", err.Error()
					r.Failed++
					return finishResult(r), fmt.Errorf("回收失败，后续项目未执行：%w", err)
				}
			}
		} else if err == nil {
			// Remove is non-recursive. New children make directory removal fail.
			err = root.Remove(it.row.Name)
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				r.Cancelled = true
				return finishResult(r), err
			}
			row.Status, row.Detail = "失败", err.Error()
			r.Failed++
		} else {
			row.Status, row.Detail = "成功", ""
			r.Success++
			if it.info.IsDir() {
				r.RemovedDirs++
			} else {
				r.RemovedFiles++
				r.Bytes += it.info.Size()
			}
		}
		if progress != nil {
			progress(Progress{Stage: "清空目录", Done: i + 1, Total: p.Count(), Bytes: r.Bytes})
		}
	}
	return finishResult(r), nil
}

func WithoutExtension(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return name
}
