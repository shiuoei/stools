package ocr

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

const flag = "--stools-ocr-v6"
const maxPNG = 100 << 20
const maxReply = 2 << 20
const Available = true

func send(w io.Writer, data []byte) error {
	if binary.Write(w, binary.LittleEndian, uint32(len(data))) != nil {
		return invalid
	}
	_, err := w.Write(data)
	return err
}
func receive(r io.Reader, limit int) ([]byte, error) {
	var n uint32
	if binary.Read(r, binary.LittleEndian, &n) != nil || int(n) > limit {
		return nil, invalid
	}
	buf := make([]byte, n)
	_, err := io.ReadFull(r, buf)
	return buf, err
}
func serve(dir, mode string) error {
	release, err := hold(dir, mode)
	if err != nil {
		return err
	}
	defer release()
	model, err := load(dir, mode)
	if err != nil {
		return err
	}
	defer model.close()
	for {
		data, err := receive(os.Stdin, maxPNG)
		if err != nil {
			return err
		}
		var lines []Line
		if len(data) != 0 {
			cfg, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil || int64(cfg.Width)*int64(cfg.Height) > 24000000 {
				return invalid
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				return invalid
			}
			lines, err = model.recognize(img)
			if err != nil {
				return err
			}
		}
		encoded, err := json.Marshal(lines)
		if err != nil || len(encoded) > maxReply || send(os.Stdout, encoded) != nil {
			return invalid
		}
	}
}
func HandleWorker() {
	if len(os.Args) == 4 && os.Args[1] == flag {
		defer func() {
			if recover() != nil {
				os.Exit(1)
			}
		}()
		if serve(os.Args[2], os.Args[3]) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
}

type process struct {
	cmd  *exec.Cmd
	w    io.WriteCloser
	r    io.ReadCloser
	mode string
	idle *time.Timer
}
type Client struct {
	mu      sync.Mutex
	current *process
}

func (c *Client) stop() {
	p := c.current
	if p == nil {
		return
	}
	c.current = nil
	if p.idle != nil {
		p.idle.Stop()
	}
	p.cmd.Process.Kill()
	p.cmd.Wait()
}
func (c *Client) Close() { c.mu.Lock(); defer c.mu.Unlock(); c.stop() }

func (c *Client) start(mode string) error {
	exe, err := os.Executable()
	if err != nil {
		return invalid
	}
	dir, state := locate(cacheDir(), exe)
	if state == Missing {
		return ErrMissing
	}
	if state == Damaged {
		return invalid
	}
	cmd := exec.Command(exe, flag, dir, mode)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	w, err := cmd.StdinPipe()
	if err != nil {
		return invalid
	}
	r, err := cmd.StdoutPipe()
	if err != nil {
		w.Close()
		return invalid
	}
	if cmd.Start() != nil {
		return invalid
	}
	c.current = &process{cmd: cmd, w: w, r: r, mode: mode}
	return nil
}

// A zero-length request preloads the sessions without sending any pixels.
func (c *Client) Run(ctx context.Context, mode string, data []byte) ([]Line, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if mode != "tiny" && mode != "small" || len(data) > maxPNG {
		return nil, invalid
	}
	if c.current != nil && c.current.mode != mode {
		c.stop()
	}
	if c.current == nil {
		if err := c.start(mode); err != nil {
			return nil, err
		}
	}
	p := c.current
	if p.idle != nil {
		p.idle.Stop()
	}
	stop := context.AfterFunc(ctx, func() { p.cmd.Process.Kill() })
	var lines []Line
	err := send(p.w, data)
	if err == nil {
		var reply []byte
		reply, err = receive(p.r, maxReply)
		if err == nil {
			err = json.Unmarshal(reply, &lines)
		}
	}
	if !stop() || ctx.Err() != nil || err != nil {
		c.stop()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, invalid
	}
	var idle *time.Timer
	idle = time.AfterFunc(5*time.Minute, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.current == p && p.idle == idle {
			c.stop()
		}
	})
	p.idle = idle
	if len(data) > 0 && len(lines) == 0 {
		return nil, errors.New("没有识别到文字")
	}
	return lines, nil
}
