package cutoutproc

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/shiuoei/stools/internal/cutoutpack"
	"golang.org/x/sys/windows"
)

const WorkerFlag = "--stools-cutout-worker"

// Offsets in pointers checked with offsetof(OrtApi, member)/sizeof(void*)
// against onnxruntime_c_api.h v1.23.2, ORT_API_VERSION 23, Windows x64.
// Only the hash-pinned DLL and fixed U2Netp graph can reach this binding.
const (
	createEnv         = 3
	disableTelemetry  = 6
	createSession     = 7
	runSession        = 9
	createOptions     = 10
	disableMemPattern = 17
	disableArena      = 19
	setThreads        = 24
	createTensor      = 49
	cpuMemory         = 69
	releaseEnv        = 92
	releaseStatus     = 93
	releaseMemory     = 94
	releaseSession    = 95
	releaseValue      = 96
	releaseOptions    = 100
)

type apiTable [releaseOptions + 1]uintptr

func (a *apiTable) call(slot int, args ...uintptr) bool {
	status, _, _ := syscall.SyscallN(a[slot], args...)
	if status != 0 {
		syscall.SyscallN(a[releaseStatus], status)
		return false
	}
	return true
}

// All buffers shared with the native API stay pinned until the corresponding
// OrtValue has been released, including the preallocated output.
func pin[T any](p *runtime.Pinner, v *T) uintptr {
	p.Pin(v)
	return uintptr(unsafe.Pointer(v))
}

func infer(dir string, input []float32) ([]float32, error) {
	release, err := cutoutpack.Hold(context.Background(), dir)
	if err != nil {
		return nil, err
	}
	defer release()
	dll, err := windows.LoadLibraryEx(filepath.Join(dir, "onnxruntime.dll"), 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, err
	}
	// The worker exits immediately after one call. Keep the DLL loaded for
	// the lifetime of the process, including ORT's thread-local destructors.
	base, err := windows.GetProcAddress(dll, "OrtGetApiBase")
	if err != nil {
		return nil, err
	}
	addr, _, _ := syscall.SyscallN(base)
	var getAPI uintptr
	if windows.ReadProcessMemory(windows.CurrentProcess(), addr, (*byte)(unsafe.Pointer(&getAPI)), unsafe.Sizeof(getAPI), nil) != nil || getAPI == 0 {
		return nil, invalid
	}
	table, _, _ := syscall.SyscallN(getAPI, 23)
	var api apiTable
	if table == 0 || windows.ReadProcessMemory(windows.CurrentProcess(), table, (*byte)(unsafe.Pointer(&api)), unsafe.Sizeof(api), nil) != nil {
		return nil, invalid
	}

	var p runtime.Pinner
	defer p.Unpin()
	var env, options, session, memory, in, out uintptr
	label := []byte("cutout\x00")
	if !api.call(createEnv, 4, pin(&p, &label[0]), pin(&p, &env)) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseEnv], env)
	if !api.call(disableTelemetry, env) || !api.call(createOptions, pin(&p, &options)) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseOptions], options)
	path, err := windows.UTF16FromString(filepath.Join(dir, "model.onnx"))
	if err != nil || !api.call(setThreads, options, uintptr(min(4, runtime.NumCPU()))) || !api.call(disableArena, options) || !api.call(disableMemPattern, options) || !api.call(createSession, env, pin(&p, &path[0]), options, pin(&p, &session)) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseSession], session)
	if !api.call(cpuMemory, 1, 0, pin(&p, &memory)) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseMemory], memory)
	tensor := func(buf []float32, channels int64, val *uintptr) bool {
		shape := [4]int64{1, channels, 320, 320}
		return api.call(createTensor, memory, pin(&p, &buf[0]), uintptr(len(buf)*4), pin(&p, &shape[0]), 4, 1, pin(&p, val))
	}
	if !tensor(input, 3, &in) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseValue], in)
	result := make([]float32, 320*320)
	if !tensor(result, 1, &out) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseValue], out)
	x, y := []byte("input.1\x00"), []byte("1959\x00")
	xName, yName := pin(&p, &x[0]), pin(&p, &y[0])
	if !api.call(runSession, session, 0, pin(&p, &xName), pin(&p, &in), 1, pin(&p, &yName), 1, pin(&p, &out)) {
		return nil, invalid
	}
	for i, v := range result {
		if math.IsNaN(float64(v)) || v < -1e-6 || v > 1.000001 {
			return nil, invalid
		}
		result[i] = max(0, min(1, v))
	}
	return result, nil
}

func Serve(dir string, r io.Reader, w io.Writer) error {
	var h header
	if binary.Read(r, binary.LittleEndian, &h) != nil || h.ID == 0 || h != (header{0x31545543, 1, 1, h.ID, 0}) {
		return invalid
	}
	h.Kind = 2
	if binary.Write(w, binary.LittleEndian, h) != nil {
		return invalid
	}
	var got header
	h.Kind, h.Length = 3, 3*320*320*4
	if binary.Read(r, binary.LittleEndian, &got) != nil || h != got {
		return invalid
	}
	input := make([]float32, 3*320*320)
	if binary.Read(r, binary.LittleEndian, input) != nil {
		return invalid
	}
	values, err := infer(dir, input)
	if err != nil {
		return err
	}
	h.Kind, h.Length = 4, 320*320*4
	if binary.Write(w, binary.LittleEndian, h) != nil {
		return invalid
	}
	return binary.Write(w, binary.LittleEndian, values)
}

// HandleWorker runs before the app's single-instance lock, settings or logging.
func HandleWorker() {
	if len(os.Args) == 3 && os.Args[1] == WorkerFlag {
		if Serve(os.Args[2], os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
}
