// Package cutoutproc runs one supervised, offline model invocation.
package cutoutproc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/cutout"
	"golang.org/x/sys/windows"
)

type header struct {
	Magic         uint32
	Version, Kind uint16
	ID            uint64
	Length        uint32
}

var invalid = errors.New("抠图组件通信异常")

func exchange(w io.Writer, r io.Reader, id uint64, input []float32) ([]float32, error) {
	frame := header{0x31545543, 1, 1, id, 0}
	send := func() error { return binary.Write(w, binary.LittleEndian, frame) }
	expect := func() error {
		var got header
		if err := binary.Read(r, binary.LittleEndian, &got); err != nil || got != frame {
			return invalid
		}
		return nil
	}
	if send() != nil {
		return nil, invalid
	}
	frame.Kind = 2
	if err := expect(); err != nil {
		return nil, err
	}
	frame.Kind, frame.Length = 3, uint32(len(input)*4)
	if send() != nil || binary.Write(w, binary.LittleEndian, input) != nil {
		return nil, invalid
	}
	frame.Kind, frame.Length = 4, frame.Length/3
	if err := expect(); err != nil {
		return nil, err
	}
	values := make([]float32, len(input)/3)
	if binary.Read(r, binary.LittleEndian, values) != nil {
		return nil, invalid
	}
	var end [1]byte
	if n, err := r.Read(end[:]); n != 0 || err != io.EOF {
		return nil, invalid
	}
	return values, nil
}

// Run requires a verified component directory held by the caller.
// The worker waits for Start so no model can load before job assignment.
func Run(ctx context.Context, dir string, model cutout.Model, id uint64, input []float32) ([]float32, uint64, error) {
	return run(ctx, dir, model, id, input, filepath.Join(dir, "cutout-worker.exe"))
}

// Local launches this application in worker mode, before MyGo startup.
func Local(ctx context.Context, dir string, id uint64, input []float32) ([]float32, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	values, _, err := run(ctx, dir, cutout.U2NetP, id, input, exe, WorkerFlag, dir)
	return values, err
}

func run(ctx context.Context, dir string, model cutout.Model, id uint64, input []float32, exe string, args ...string) ([]float32, uint64, error) {
	if !filepath.IsAbs(dir) || id == 0 || model.Side() == 0 || len(input) != 3*model.Side()*model.Side() {
		return nil, 0, invalid
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, 0, err
	}
	defer windows.CloseHandle(job)
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	size := uint32(unsafe.Sizeof(info))
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), size); err != nil {
		return nil, 0, err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, 0, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return nil, 0, err
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, p)
		windows.CloseHandle(p)
	}
	var values []float32
	if err == nil {
		values, err = exchange(in, out, id, input)
	}
	if err != nil {
		// EOF may be a normal rejection by the worker. Close our end first
		// so a worker waiting for more input can report its exit code.
		in.Close()
		out.Close()
	}
	wait := cmd.Wait()
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	if wait != nil {
		return nil, 0, fmt.Errorf("抠图组件退出（代码 %d）", cmd.ProcessState.ExitCode())
	}
	if err != nil {
		return nil, 0, err
	}
	if err = windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), size, nil); err != nil {
		return nil, 0, err
	}
	return values, uint64(info.PeakProcessMemoryUsed), nil
}
