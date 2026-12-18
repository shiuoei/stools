package ocr

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type artifact struct {
	name, hash string
	size       int64
}

var files = []artifact{
	{"onnxruntime.dll", "dec964ab1ee36cc9b0ae247d13b376627992fc57dec0454354017ab8fd84f1ea", 14186016},
	{"small_det.onnx", "d73e0058b7a8086bbd57f3d10b8bcd4ff95363f67e06e2762b5e814fe9c9410e", 9880512},
	{"small_rec.onnx", "5435fd747c9e0efe15a96d0b378d5bd157e9492ed8fd80edf08f30d02fa24634", 21159378},
	{"small_rec.yml", "ab078671bb49f06228eadccd34f1bb501e157f7a047095ffb943ba81512c77d1", 150579},
	{"tiny_det.onnx", "193bab7a04fca699a6c82e6abb5b81bdb28177f0abd4062552b04908dafb19f8", 1780590},
	{"tiny_rec.onnx", "9ef676d6ed3c88256a2d92c640c44f25b0c40947e111b14b8be8f594091563e6", 4462639},
	{"tiny_rec.yml", "66170210bad538e83fff3c4a3867e547d6bf20b50d64b20347c4b913f3034ea1", 55571},
}

func (a artifact) verify(src io.Reader, dst io.Writer) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, dst), io.LimitReader(src, a.size+1))
	if err != nil || n != a.size || fmt.Sprintf("%x", h.Sum(nil)) != a.hash {
		return invalid
	}
	return nil
}

// Deny writes and renames between digest verification and native loading.
func hold(dir, mode string) (func(), error) {
	var held []*os.File
	closeAll := func() {
		for _, f := range held {
			f.Close()
		}
	}
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) || (mode != "tiny" && mode != "small") {
		return nil, invalid
	}
	for _, a := range append([]artifact{{}}, files...) {
		if a.name != "" && a != files[0] && !strings.HasPrefix(a.name, mode+"_") {
			continue
		}
		path := filepath.Join(dir, a.name)
		p, err := windows.UTF16PtrFromString(path)
		if err != nil {
			closeAll()
			return nil, invalid
		}
		flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
		if a.name == "" {
			flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
		}
		h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, flags, 0)
		if err != nil {
			closeAll()
			return nil, invalid
		}
		f := os.NewFile(uintptr(h), path)
		held = append(held, f)
		var info windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (a.name != "" && a.verify(f, io.Discard) != nil) {
			closeAll()
			return nil, invalid
		}
	}
	return closeAll, nil
}

func fetch(ctx context.Context, url string, a artifact, dir string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return invalid
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return invalid
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return invalid
	}
	return write(dir, a, resp.Body)
}
func write(dir string, a artifact, src io.Reader) error {
	f, err := os.OpenFile(filepath.Join(dir, a.name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = a.verify(src, f); err != nil {
		return err
	}
	return f.Close()
}
func runtimeDLL(ctx context.Context, dir string) error {
	const sdk = "onnxruntime-win-x64-1.23.2"
	archive := artifact{sdk + ".zip", "0b38df9af21834e41e73d602d90db5cb06dbd1ca618948b8f1d66d607ac9f3cd", 78127794}
	if err := fetch(ctx, "https://github.com/microsoft/onnxruntime/releases/download/v1.23.2/"+archive.name, archive, dir); err != nil {
		return err
	}
	path := filepath.Join(dir, archive.name)
	defer os.Remove(path)
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name == sdk+"/lib/onnxruntime.dll" {
			r, err := f.Open()
			if err != nil {
				return err
			}
			defer r.Close()
			return write(dir, files[0], r)
		}
	}
	return invalid
}
func cacheDir() string {
	root, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(root, "STools", "ocr", "v6-1")
}

// The settings panel and worker must agree on which copy takes precedence.
func locate(cache, exe string) (string, ComponentState) {
	bundle := filepath.Join(filepath.Dir(exe), "ocr")
	for _, candidate := range []struct {
		dir   string
		state ComponentState
	}{{cache, Installed}, {bundle, Bundled}} {
		if candidate.dir == "" {
			continue
		}
		_, err := os.Stat(filepath.Join(candidate.dir, files[0].name))
		if err == nil {
			return candidate.dir, candidate.state
		}
		if !os.IsNotExist(err) {
			return "", Damaged
		}
	}
	for _, dir := range []string{cache, bundle} {
		if dir != "" {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				return "", Damaged
			}
		}
	}
	return "", Missing
}

func Inspect(ctx context.Context) ComponentState {
	exe, err := os.Executable()
	if err != nil {
		return Damaged
	}
	dir, state := locate(cacheDir(), exe)
	if dir == "" {
		return state
	}
	for _, mode := range []string{"small", "tiny"} {
		if ctx.Err() != nil {
			return Unknown
		}
		release, err := hold(dir, mode)
		if err != nil {
			return Damaged
		}
		release()
	}
	return state
}

func Install(ctx context.Context) error {
	dst := cacheDir()
	if dst == "" {
		return invalid
	}
	switch Inspect(ctx) {
	case Installed, Bundled:
		return nil
	case Missing:
	default:
		return invalid
	}
	root := filepath.Dir(dst)
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return err
	}
	defer func() {
		for _, a := range files {
			os.Remove(filepath.Join(dir, a.name))
		}
		os.Remove(dir)
	}()
	if err = runtimeDLL(ctx, dir); err != nil {
		return err
	}
	for _, a := range files[1:] {
		model := strings.Split(a.name, ".")[0]
		url := "https://huggingface.co/PaddlePaddle/PP-OCRv6_" + model + "_onnx/resolve/main/inference" + filepath.Ext(a.name)
		if err = fetch(ctx, url, a, dir); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return os.Rename(dir, dst)
}
