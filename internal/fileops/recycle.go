// Package fileops provides OS file integrations without owning UI state.
package fileops

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

const RecycleHelperFlag = "--stools-recycle-helper"

func SupportsRecycle() bool { return runtime.GOOS == "windows" }

type recycleRequest struct {
	Path string
	Quit bool
}
type recycleResponse struct {
	Ready, OK bool
	Error     string
}

// Recycler runs MyGo's existing recycle-bin implementation on the helper's
// main thread. Slow shell operations therefore never block the visible app.
// One child serves an entire clear operation; paths are pipe data, not argv.
type Recycler struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  io.ReadCloser
	enc  *json.Encoder
	dec  *json.Decoder
	once sync.Once
}

func NewRecycler() (*Recycler, error) {
	if !SupportsRecycle() {
		return nil, errors.New("当前平台未启用回收站处理，可明确选择永久清空")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, RecycleHelperFlag)
	configureHelper(cmd)
	// Test automation must never be inherited by the headless helper.
	for _, env := range os.Environ() {
		key, _, _ := strings.Cut(env, "=")
		if !strings.EqualFold(key, "MYGO_AUTOMATION") {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return nil, err
	}
	r := &Recycler{cmd: cmd, in: in, out: out, enc: json.NewEncoder(in), dec: json.NewDecoder(out)}
	ready := make(chan error, 1)
	go func() {
		var response recycleResponse
		err := r.dec.Decode(&response)
		if err == nil && !response.Ready {
			err = errors.New("回收站辅助进程初始化失败")
		}
		ready <- err
	}()
	select {
	case err := <-ready:
		if err == nil {
			return r, nil
		}
	case <-time.After(15 * time.Second):
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	in.Close()
	out.Close()
	return nil, errors.New("回收站辅助进程无法启动")
}

// Cancellation is observed between files; an already-started shell operation
// is allowed to return so its actual result is known before shutdown.
func (r *Recycler) Trash(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.enc.Encode(recycleRequest{Path: path}); err != nil {
		return errors.New("回收站辅助进程已退出")
	}
	var response recycleResponse
	if err := r.dec.Decode(&response); err != nil {
		return errors.New("系统回收结果未知，已停止处理；请检查该文件")
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	return nil
}

func (r *Recycler) Close() error {
	r.once.Do(func() {
		_ = r.enc.Encode(recycleRequest{Quit: true})
		_ = r.in.Close()
		done := make(chan error, 1)
		go func() { done <- r.cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = r.cmd.Process.Kill()
			<-done
		}
		_ = r.out.Close()
	})
	return nil
}

// ServeRecycle is called only inside the explicit helper process, on its native
// main thread. It never reads directories recursively and never writes logs.
func ServeRecycle(in io.Reader, out io.Writer, trash func(string) error) error {
	enc := json.NewEncoder(out)
	if err := enc.Encode(recycleResponse{Ready: true}); err != nil {
		return err
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 256<<10)
	for scanner.Scan() {
		var request recycleRequest
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			return errors.New("无效回收请求")
		}
		if request.Quit {
			return nil
		}
		response := recycleResponse{}
		st, err := os.Lstat(request.Path)
		if err != nil || !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 {
			response.Error = "回收目标不是普通文件或已变化"
		} else if err := trash(request.Path); err != nil {
			response.Error = err.Error()
		} else {
			response.OK = true
		}
		if err := enc.Encode(response); err != nil {
			return err
		}
	}
	return scanner.Err()
}
