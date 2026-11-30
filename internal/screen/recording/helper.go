// Package recording supervises the isolated OS recording helper.
package recording

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"sync"
	"time"

	"github.com/shiuoei/stools/internal/tool/recorder"
)

type Engine struct{ Executable string }

func (e Engine) Run(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
	if err := c.Validate(); err != nil {
		return err
	}
	return e.execute(ctx, "prepare", c, nil, emit)
}

func (e Engine) RunControlled(ctx context.Context, c recorder.Config, requests <-chan bool, emit func(recorder.Event)) error {
	if err := c.Validate(); err != nil {
		return err
	}
	return e.execute(ctx, "prepare", c, requests, emit)
}

func (e Engine) Recover(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
	if err := c.ValidateRecovery(); err != nil {
		return err
	}
	return e.execute(ctx, "recover", c, nil, emit)
}

func (e Engine) TestAudio(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
	if err := c.ValidateAudio(); err != nil {
		return err
	}
	if !c.SystemAudio && !c.Microphone {
		return errors.New("请先开启需要检测的声音源")
	}
	return e.execute(ctx, "test-audio", c, nil, emit)
}

func (e Engine) execute(ctx context.Context, command string, c recorder.Config, requests <-chan bool, emit func(recorder.Event)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command(e.Executable)
	configure(cmd)
	cmd.Stderr = io.Discard // Never persist panic payloads or media diagnostics.
	input, err := cmd.StdinPipe()
	if err != nil {
		return errors.New("无法创建录制控制管道")
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("无法创建录制事件管道")
	}
	defer output.Close()
	if err = cmd.Start(); err != nil {
		return errors.New("无法启动录制引擎，请使用完整的 STools 构建")
	}
	closeJob, err := supervise(cmd)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return err
	}
	defer closeJob()
	if err = recorder.WriteMessage(input, recorder.Message{Command: command, Config: &c}); err != nil {
		closeJob()
		cmd.Wait()
		return errors.New("无法发送录制参数")
	}
	var timerMu sync.Mutex
	var inputMu sync.Mutex
	controlCtx, finishControls := context.WithCancel(ctx)
	defer finishControls()
	if requests != nil {
		go func() {
			for {
				select {
				case <-controlCtx.Done():
					return
				case paused, ok := <-requests:
					if !ok {
						return
					}
					name := "resume"
					if paused {
						name = "pause"
					}
					inputMu.Lock()
					err := recorder.WriteMessage(input, recorder.Message{Command: name})
					inputMu.Unlock()
					if err != nil {
						closeJob()
						return
					}
				}
			}
		}()
	}
	var killTimer *time.Timer
	stop := context.AfterFunc(ctx, func() {
		// Arm the kill timer before attempting IPC: a blocked write must not
		// prevent the parent from reclaiming an unresponsive helper.
		timerMu.Lock()
		killTimer = time.AfterFunc(12*time.Second, closeJob)
		timerMu.Unlock()
		inputMu.Lock()
		_ = recorder.WriteMessage(input, recorder.Message{Command: "stop"})
		inputMu.Unlock()
		input.Close()
	})
	defer func() {
		stop()
		timerMu.Lock()
		if killTimer != nil {
			killTimer.Stop()
		}
		timerMu.Unlock()
	}()
	terminal, started, finalizing, paused := false, false, false, false
	var resultErr error
	var partialPath string
	for {
		m, readErr := recorder.ReadMessage(output)
		if readErr == io.EOF {
			break
		}
		if readErr != nil || m.Event == nil || m.Config != nil || m.Command != "" {
			resultErr = errors.New("录制引擎返回了无效协议消息")
			closeJob()
			break
		}
		v := *m.Event
		if command == "recover" {
			if terminal || (v.State != "recovering" && v.State != "completed" && v.State != "failed") || v.State == "completed" && (v.Path != c.Output || v.Frames == 0) {
				resultErr = errors.New("恢复引擎返回无效状态")
				closeJob()
				break
			}
			if v.State == "failed" {
				resultErr = errors.New(v.Code)
			}
			terminal = v.State == "completed" || v.State == "failed"
			emit(v)
			continue
		}
		if command == "test-audio" {
			if terminal || v.Path != "" || (v.State != "testing-audio" && v.State != "tested" && v.State != "failed") || v.SystemLevel < 0 || v.SystemLevel > 1 || v.MicrophoneLevel < 0 || v.MicrophoneLevel > 1 {
				resultErr = errors.New("声音检测返回了无效状态")
				closeJob()
				break
			}
			if v.State == "failed" {
				resultErr = errors.New(v.Code)
			}
			terminal = v.State == "tested" || v.State == "failed"
			emit(v)
			continue
		}
		if v.Path != "" {
			partialPath = v.Path
		} else {
			v.Path = partialPath
		}
		if terminal {
			resultErr = errors.New("录制引擎在结束后仍返回状态")
			closeJob()
			break
		}
		switch v.State {
		case "prepared", "countdown", "starting":
		case "started":
			if started {
				resultErr = errors.New("录制引擎重复开始")
			}
			started = true
		case "recording":
			if !started || paused {
				resultErr = errors.New("录制状态顺序无效")
			}
		case "paused":
			if !started || finalizing {
				resultErr = errors.New("暂停状态顺序无效")
			}
			paused = true
		case "resuming":
			if !paused || finalizing {
				resultErr = errors.New("继续状态顺序无效")
			}
		case "resumed":
			if !paused || finalizing {
				resultErr = errors.New("继续确认顺序无效")
			}
			paused = false
		case "finalizing":
			finalizing = true
		case "completed":
			if !started || !finalizing || v.Path != c.Output {
				resultErr = errors.New("录制完成状态无效")
			}
			terminal = true
		case "canceled":
			terminal = true
		case "failed":
			resultErr = errors.New(v.Code)
			terminal = true
		default:
			resultErr = errors.New("未知录制状态")
		}
		if resultErr != nil && v.State != "failed" {
			closeJob()
			break
		}
		emit(v)
	}
	input.Close()
	if waitErr := cmd.Wait(); waitErr != nil && resultErr == nil {
		resultErr = errors.New("录制引擎异常退出，视频可能未完成")
	}
	if resultErr == nil && !terminal {
		resultErr = errors.New("录制引擎未确认保存完成")
	}
	return resultErr
}
