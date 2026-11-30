package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/shiuoei/stools/internal/tool/recorder"
)

// RecoverRecordingPrefix copies only complete fragments from an immutable
// source snapshot. The original is never opened for writing or deleted.
func RecoverRecordingPrefix(ctx context.Context, source, target string, progress func(int64, int64)) error {
	if err := (recorder.Config{RecoverSource: source, Output: target}).ValidateRecovery(); err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(source))
	if err != nil {
		return errors.New("无法打开原录像目录")
	}
	defer root.Close()
	before, err := root.Lstat(filepath.Base(source))
	if err != nil || !before.Mode().IsRegular() {
		return errors.New("请选择普通 MP4 文件，不支持链接")
	}
	f, err := root.Open(filepath.Base(source))
	if err != nil {
		return errors.New("无法读取原录像")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !sameRecordingFile(before, opened) {
		return errors.New("原录像已变化")
	}
	prefix, err := recorder.RecoverablePrefix(ctx, f, before.Size())
	if err != nil {
		return err
	}
	return WriteExclusive(ctx, target, func(w io.Writer) error {
		reader := io.NewSectionReader(f, 0, prefix)
		buf := make([]byte, 256<<10)
		var copied int64
		last := time.Now()
		if progress != nil {
			progress(0, prefix)
		}
		for copied < prefix {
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
				copied += int64(n)
			}
			if err != nil && err != io.EOF {
				return err
			}
			if err == io.EOF && copied < prefix {
				return io.ErrUnexpectedEOF
			}
			if progress != nil && (copied == prefix || time.Since(last) >= 100*time.Millisecond) {
				progress(copied, prefix)
				last = time.Now()
			}
		}
		after, err := f.Stat()
		if err != nil || !sameRecordingFile(before, after) {
			return errors.New("原录像仍在变化，请停止录制后重试")
		}
		return nil
	})
}
