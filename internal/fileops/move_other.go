//go:build !windows

package fileops

import (
	"context"
	"errors"
	"os"
)

func MoveNoReplace(ctx context.Context, root *os.Root, old, target string, expected os.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := root.Link(old, target); err != nil {
		return err
	}
	removeTarget := func() {
		if st, e := root.Lstat(target); e == nil && os.SameFile(expected, st) {
			_ = root.Remove(target)
		}
	}
	st, err := root.Lstat(old)
	if err != nil || !os.SameFile(expected, st) || st.Size() != expected.Size() || !st.ModTime().Equal(expected.ModTime()) {
		removeTarget()
		return errors.New("源文件已变化")
	}
	if err := ctx.Err(); err != nil {
		removeTarget()
		return err
	}
	if err := root.Remove(old); err != nil {
		removeTarget()
		return err
	}
	return nil
}
