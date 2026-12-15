// Package cutoutpack installs the two pinned data files for local CPU inference.
// No downloaded scripts, helpers, custom operators or configuration are used.
package cutoutpack

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	Version = "u2netp-ort-1.23.2-v1"
	Bundle  = "cutout-u2netp.zip"
	sdk     = "onnxruntime-win-x64-1.23.2"
)

type artifact struct {
	name string
	size int64
	hash string
}

var (
	engine     = artifact{"onnxruntime.dll", 14186016, "dec964ab1ee36cc9b0ae247d13b376627992fc57dec0454354017ab8fd84f1ea"}
	model      = artifact{"model.onnx", 4574861, "309c8469258dda742793dce0ebea8e6dd393174f89934733ecc8b14c76f4ddd8"}
	archive    = artifact{sdk + ".zip", 78127794, "0b38df9af21834e41e73d602d90db5cb06dbd1ca618948b8f1d66d607ac9f3cd"}
	errInvalid = errors.New("组件大小或校验值不匹配")
)

type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (a artifact) verify(ctx context.Context, src io.Reader, dst io.Writer) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, dst), io.LimitReader(reader{ctx, src}, a.size+1))
	if err != nil {
		return err
	}
	if n != a.size || hex.EncodeToString(h.Sum(nil)) != a.hash {
		return errInvalid
	}
	return ctx.Err()
}
func (a artifact) write(ctx context.Context, dir string, r io.Reader) error {
	f, err := os.OpenFile(filepath.Join(dir, a.name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = a.verify(ctx, r, f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return f.Close()
}

func unpack(ctx context.Context, dir, path string, files map[string]artifact) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > archive.size {
		return errInvalid
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil || len(z.File) > 128 {
		return errInvalid
	}
	// Never use the archive name as a destination. Skip all unrelated files.
	_, sdkArchive := files[sdk+"/lib/"+engine.name]
	seen := make(map[string]bool)
	for _, entry := range z.File {
		key := strings.ToLower(entry.Name)
		if seen[key] || !filepath.IsLocal(entry.Name) || strings.ContainsAny(entry.Name, ":\\") || strings.Contains("/"+entry.Name+"/", "/../") || entry.Mode()&os.ModeSymlink != 0 {
			return errInvalid
		}
		seen[key] = true
		a, ok := files[entry.Name]
		if !ok {
			if !sdkArchive && !allowedNotice(entry) {
				return errInvalid
			}
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 != uint64(a.size) {
			return errInvalid
		}
		r, e := entry.Open()
		if e != nil {
			return e
		}
		e = a.write(ctx, dir, r)
		r.Close()
		if e != nil {
			return e
		}
		delete(files, entry.Name)
	}
	if len(files) != 0 {
		return errInvalid
	}
	return nil
}

func allowedNotice(f *zip.File) bool {
	switch f.Name {
	case "LICENSE", "ThirdPartyNotices.txt", "U2Net-LICENSE.txt", "rembg-LICENSE.txt":
		return f.Mode().IsRegular() && f.UncompressedSize64 <= 4<<20
	}
	return false
}

var ErrBusy = errors.New("组件正在使用，请稍后重试")
var ErrSpace = errors.New("磁盘空间不足，请先释放空间")
var ErrProbe = errors.New("组件自检失败，请检查 x64 VC++ 运行库")

type Probe func(context.Context, string) error

func Install(ctx context.Context, root, bundle string) (string, error) {
	return Prepare(ctx, root, bundle, nil, nil)
}

func Prepare(ctx context.Context, root, bundle string, progress Progress, probe Probe) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	release, err := lockRoot(root)
	if err != nil {
		return "", err
	}
	defer release()
	needed := engine.size + model.size + (64 << 20)
	if bundle == "" {
		for _, a := range []artifact{archive, model} {
			needed += a.size
			if st, e := os.Lstat(filepath.Join(root, a.partial())); e == nil && st.Mode().IsRegular() && st.Size() <= a.size {
				needed -= st.Size()
			}
		}
		defer func() {
			if ctx.Err() != nil {
				clearPartial(root)
			}
		}()
	}
	if err = checkSpace(root, uint64(needed)); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return "", err
	}
	staged := true
	defer func() {
		if !staged {
			return
		}
		for _, a := range []artifact{engine, model} {
			_ = os.Remove(filepath.Join(dir, a.name))
		}
		_ = os.Remove(dir)
	}()
	if bundle != "" {
		progress.report("正在导入并校验离线组件", 0)
		err = unpack(ctx, dir, bundle, map[string]artifact{engine.name: engine, model.name: model})
	} else {
		err = fetch(ctx, root, dir, progress)
	}
	if err != nil {
		return "", err
	}
	if probe != nil {
		progress.report("正在进行本地推理自检", 0)
		if err = probe(ctx, dir); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", ErrProbe
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	progress.report("正在安装组件", 0)
	target := filepath.Join(root, Version+"-"+strings.TrimPrefix(filepath.Base(dir), ".install-"))
	previous := Find(ctx, root)
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = os.Rename(dir, target); err != nil {
		return "", err
	}
	staged = false
	if err = activate(root, target, previous); err != nil {
		staged = os.Rename(target, dir) == nil
		return "", err
	}
	clearPartial(root)
	return target, nil
}
