// Package pdfcheck verifies local PDF structure without rewriting the document.
package pdfcheck

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

type Evidence struct {
	Path  string
	Bytes int64
}

func Verify(ctx context.Context, directory, name string) (out Evidence, err error) {
	if err := ctx.Err(); err != nil {
		return out, err
	}
	defer func() {
		if recover() != nil {
			out = Evidence{}
			err = errors.New("PDF 解析异常，请人工核验")
		}
	}()
	if filepath.Base(name) != name {
		return out, errors.New("PDF 文件名无效")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	root, err := os.OpenRoot(directory)
	if err != nil {
		return out, errors.New("无法打开 PDF 所在目录")
	}
	defer root.Close()
	entry, err := root.Lstat(name)
	if err != nil {
		return out, errors.New("PDF 文件尚未就绪")
	}
	if linked(entry) || !entry.Mode().IsRegular() {
		return out, errors.New("PDF 须为普通文件，不能是链接或目录")
	}
	f, err := root.Open(name)
	if err != nil {
		return out, errors.New("PDF 正在写入或无法打开")
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !os.SameFile(entry, before) || before.Size() < 12 || before.Size() > 64<<20 {
		return out, errors.New("PDF 为空、已变化或超过 64 MiB")
	}
	var header [5]byte
	if _, err = io.ReadFull(f, header[:]); err != nil || string(header[:]) != "%PDF-" {
		return out, errors.New("文件不是 PDF，可能是登录页或错误页面")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return out, err
	}
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		return out, errors.New("PDF 校验器初始化失败")
	}
	conf.Offline = true
	conf.ValidateLinks = false
	conf.Optimize = false
	if err = api.Validate(ctx, f, conf, nil); err != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return out, errors.New("PDF 结构未通过核验，或文件受密码保护/格式不受支持")
	}
	after, err := f.Stat()
	current, e := root.Lstat(name)
	if err != nil || e != nil || linked(current) || !os.SameFile(before, current) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || after.Size() != current.Size() || !after.ModTime().Equal(current.ModTime()) {
		return out, errors.New("PDF 在核验时发生变化，请稍后重试")
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	absolute, err := filepath.Abs(filepath.Join(directory, name))
	if err != nil {
		return out, err
	}
	return Evidence{Path: absolute, Bytes: after.Size()}, nil
}
