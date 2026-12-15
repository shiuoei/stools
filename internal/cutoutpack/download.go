package cutoutpack

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Progress func(stage string, received, total int64)

func (p Progress) report(stage string, received int64) {
	if p != nil {
		p(stage, received, archive.size+model.size)
	}
}

var client = &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	h := req.URL.Hostname()
	if len(via) > 4 || req.URL.Scheme != "https" || (h != "github.com" && !strings.HasSuffix(h, ".githubusercontent.com")) {
		return errInvalid
	}
	return nil
}}

func (a artifact) partial() string { return ".download-" + a.hash }

func strongTag(tag string) bool {
	return len(tag) >= 2 && len(tag) <= 512 && tag[0] == '"' && tag[len(tag)-1] == '"' && !strings.ContainsAny(tag[1:len(tag)-1], "\r\n\"")
}

// Retain only resumable data. The server's validator never substitutes for
// verifying the complete file against the built-in digest.
func download(ctx context.Context, c *http.Client, url, root string, a artifact, base int64, progress Progress) error {
	path := filepath.Join(root, a.partial())
	etag := path + ".etag"
	reset := func() { _ = os.Remove(path); _ = os.Remove(etag) }
	var offset int64
	var tag string
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() {
			return errInvalid
		}
		offset = st.Size()
		tag = readSmall(etag)
	}
	verify := func() error {
		progress.report("正在校验下载文件", base+a.size)
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		defer f.Close()
		return a.verify(ctx, f, io.Discard)
	}
	defer func() {
		if ctx.Err() != nil {
			reset()
		}
	}()
	if offset == a.size {
		if verify() == nil {
			return nil
		}
		offset = 0
	}
	if offset <= 0 || offset > a.size || !strongTag(tag) {
		reset()
		offset = 0
	}
	for {
		// Treat a stalled connection as an interruption, preserving a valid
		// range for the next attempt. An explicit user cancellation clears it.
		stream, stop := context.WithCancel(ctx)
		req, e := http.NewRequestWithContext(stream, http.MethodGet, url, nil)
		if e != nil {
			stop()
			return e
		}
		req.Header.Set("Accept-Encoding", "identity")
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
			req.Header.Set("If-Range", tag)
		}
		idle := time.AfterFunc(45*time.Second, stop)
		resp, e := c.Do(req)
		if e != nil {
			idle.Stop()
			stop()
			return e
		}
		got := resp.Header.Get("ETag")
		if offset > 0 && (resp.StatusCode == 416 || resp.StatusCode == 206 && (got != tag || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, a.size-1, a.size))) {
			resp.Body.Close()
			idle.Stop()
			stop()
			reset()
			offset = 0
			continue
		}
		defer stop()
		defer idle.Stop()
		defer resp.Body.Close()
		flags := os.O_CREATE | os.O_EXCL | os.O_WRONLY
		if resp.StatusCode == 200 {
			reset()
			offset = 0
			if strongTag(got) {
				f, e := os.OpenFile(etag, flags, 0600)
				if e != nil {
					return e
				}
				_, e = f.WriteString(got)
				if closeErr := f.Close(); e != nil || closeErr != nil {
					reset()
					return errInvalid
				}
			}
		} else if resp.StatusCode == 206 && offset > 0 {
			flags = os.O_APPEND | os.O_WRONLY
		} else {
			return errInvalid
		}
		if resp.ContentLength >= 0 && resp.ContentLength != a.size-offset {
			reset()
			return errInvalid
		}
		f, e := os.OpenFile(path, flags, 0600)
		if e != nil {
			return e
		}
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() || st.Size() != offset || !singleLink(f) {
			f.Close()
			return errInvalid
		}
		progress.report("正在下载组件", base+offset)
		var last time.Time
		buf := make([]byte, 128<<10)
		for {
			n, re := resp.Body.Read(buf)
			if offset+int64(n) > a.size {
				f.Close()
				reset()
				return errInvalid
			}
			if n > 0 {
				idle.Reset(45 * time.Second)
				if _, e = f.Write(buf[:n]); e != nil {
					f.Close()
					return e
				}
				offset += int64(n)
				if time.Since(last) >= 100*time.Millisecond || offset == a.size {
					progress.report("正在下载组件", base+offset)
					last = time.Now()
				}
			}
			if re != nil {
				if re != io.EOF || offset != a.size {
					f.Close()
					if !strongTag(got) {
						reset()
					}
					return io.ErrUnexpectedEOF
				}
				break
			}
		}
		idle.Stop()
		if e = f.Sync(); e != nil {
			f.Close()
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
		if e = verify(); e != nil {
			reset()
			return e
		}
		return nil
	}
}

func clearPartial(root string) {
	for _, a := range []artifact{archive, model} {
		path := filepath.Join(root, a.partial())
		for _, p := range []string{path, path + ".etag"} {
			if st, e := os.Lstat(p); e == nil && st.Mode().IsRegular() {
				_ = os.Remove(p)
			}
		}
	}
}

func fetch(ctx context.Context, root, dir string, progress Progress) error {
	if err := download(ctx, client, "https://github.com/microsoft/onnxruntime/releases/download/v1.23.2/"+archive.name, root, archive, 0, progress); err != nil {
		return err
	}
	if err := download(ctx, client, "https://github.com/danielgatis/rembg/releases/download/v0.0.0/u2netp.onnx", root, model, archive.size, progress); err != nil {
		return err
	}
	progress.report("正在解压并校验组件", 0)
	if err := unpack(ctx, dir, filepath.Join(root, archive.partial()), map[string]artifact{sdk + "/lib/" + engine.name: engine}); err != nil {
		return err
	}
	f, e := os.Open(filepath.Join(root, model.partial()))
	if e != nil {
		return e
	}
	defer f.Close()
	return model.write(ctx, dir, f)
}
