// Package ortcpu binds the CPU subset of ONNX Runtime 1.23.2 in isolated workers.
// Callers must hold the verified runtime and model files until Close.
package ortcpu

import (
	"errors"
	"golang.org/x/sys/windows"
	"runtime"
	"syscall"
	"unsafe"
)

var invalid = errors.New("无法加载或运行本地推理模型")

// Offsets in pointers checked with offsetof(OrtApi, member)/sizeof(void*)
// against onnxruntime_c_api.h v1.23.2, ORT_API_VERSION 23, Windows x64.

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

type Session struct {
	api                  apiTable
	env, session, memory uintptr
}

func Open(dllPath, modelPath string) (*Session, error) {
	dll, err := windows.LoadLibraryEx(dllPath, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, err
	}
	// Keep the DLL loaded for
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
	var env, options, session, memory uintptr
	label := []byte("stools\x00")
	if !api.call(createEnv, 4, pin(&p, &label[0]), pin(&p, &env)) {
		return nil, invalid
	}
	ok := false
	defer func() {
		if !ok {
			syscall.SyscallN(api[releaseEnv], env)
		}
	}()
	if !api.call(disableTelemetry, env) || !api.call(createOptions, pin(&p, &options)) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseOptions], options)
	path, err := windows.UTF16FromString(modelPath)
	if err != nil || !api.call(setThreads, options, uintptr(min(4, runtime.NumCPU()))) || !api.call(disableArena, options) || !api.call(disableMemPattern, options) || !api.call(createSession, env, pin(&p, &path[0]), options, pin(&p, &session)) {
		return nil, invalid
	}
	defer func() {
		if !ok {
			syscall.SyscallN(api[releaseSession], session)
		}
	}()
	if !api.call(cpuMemory, 1, 0, pin(&p, &memory)) {
		return nil, invalid
	}
	ok = true

	return &Session{api, env, session, memory}, nil
}
func (s *Session) Close() {
	syscall.SyscallN(s.api[releaseMemory], s.memory)
	syscall.SyscallN(s.api[releaseSession], s.session)
	syscall.SyscallN(s.api[releaseEnv], s.env)
}
func (s *Session) Run(xNameStr, yNameStr string, input []float32, inShape, outShape []int64) ([]float32, error) {
	if len(input) == 0 || len(inShape) == 0 || len(outShape) == 0 {
		return nil, invalid
	}
	api, memory, session := &s.api, s.memory, s.session
	var in, out uintptr
	var p runtime.Pinner
	defer p.Unpin()
	n := 1
	for _, dim := range outShape {
		if dim < 1 || dim > 64000000/int64(n) {
			return nil, invalid
		}
		n *= int(dim)
	}
	tensor := func(buf []float32, shape []int64, val *uintptr) bool {

		return api.call(createTensor, memory, pin(&p, &buf[0]), uintptr(len(buf)*4), pin(&p, &shape[0]), uintptr(len(shape)), 1, pin(&p, val))
	}
	if !tensor(input, inShape, &in) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseValue], in)
	result := make([]float32, n)
	if !tensor(result, outShape, &out) {
		return nil, invalid
	}
	defer syscall.SyscallN(api[releaseValue], out)
	x, y := []byte(xNameStr+"\x00"), []byte(yNameStr+"\x00")
	xName, yName := pin(&p, &x[0]), pin(&p, &y[0])
	if !api.call(runSession, session, 0, pin(&p, &xName), pin(&p, &in), 1, pin(&p, &yName), 1, pin(&p, &out)) {
		return nil, invalid
	}

	return result, nil
}
