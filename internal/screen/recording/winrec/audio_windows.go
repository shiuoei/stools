//go:build windows && amd64

package winrec

import (
	"encoding/binary"
	"errors"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

var ole = windows.NewLazySystemDLL("ole32.dll")
var coCreate = ole.NewProc("CoCreateInstance")
var enumeratorClass = iid("{BCDE0395-E52F-467C-8E3D-C4579291692E}")
var enumeratorID = iid("{A95664D2-9614-4F35-A746-DE8DB63617E6}")
var audioClientID = iid("{1CB9AD4C-DBFA-4C32-B178-C2F568A703B2}")
var audioCaptureID = iid("{C8ADBD64-E71E-48A0-A4DE-185C395CD317}")

// A half-second, timestamp-addressed ring. Overload fails rather than silently
// replacing already queued audio or growing memory with recording duration.
const audioCapacity = 24000

type audioTrack struct {
	client, capture uintptr
	pcm             []int16
	tags            []int64
	packets         int
	started         bool
	peak            int32
	volume          *int
	deviceID        string
}

func openAudio(loopback bool, id string) (_ *audioTrack, err error) {
	a := &audioTrack{pcm: make([]int16, audioCapacity*2), tags: make([]int64, audioCapacity)}
	defer func() {
		if err != nil {
			a.close()
		}
	}()
	en, err := audioEnumerator()
	if err != nil {
		return nil, err
	}
	defer release(&en)
	device, err := audioDevice(en, loopback, id)
	if err != nil {
		return nil, err
	}
	defer release(&device)
	a.deviceID, err = deviceIdentity(device)
	if err != nil {
		return nil, err
	}
	if err = check(call(device, 3, uintptr(unsafe.Pointer(&audioClientID)), 1, 0, uintptr(unsafe.Pointer(&a.client))), "无法打开声音设备"); err != nil {
		return nil, err
	}
	// WAVEFORMATEX is packed at two-byte alignment (18 bytes).
	var format [18]byte
	binary.LittleEndian.PutUint16(format[0:], 1)
	binary.LittleEndian.PutUint16(format[2:], 2)
	binary.LittleEndian.PutUint32(format[4:], 48000)
	binary.LittleEndian.PutUint32(format[8:], 192000)
	binary.LittleEndian.PutUint16(format[12:], 4)
	binary.LittleEndian.PutUint16(format[14:], 16)
	flags := uintptr(0x80000000 | 0x08000000) // shared-mode conversion to 48k PCM
	if loopback {
		flags |= 0x20000
	}
	if err = check(call(a.client, 3, 0, flags, 1_000_000, 0, uintptr(unsafe.Pointer(&format[0])), 0), "声音设备不支持 48 kHz 立体声采集"); err != nil {
		return nil, err
	}
	if err = check(call(a.client, 14, uintptr(unsafe.Pointer(&audioCaptureID)), uintptr(unsafe.Pointer(&a.capture))), "无法初始化声音缓冲"); err != nil {
		return nil, err
	}
	return a, nil
}
func (a *audioTrack) start() error {
	if err := check(call(a.client, 10), "无法开始声音采集"); err != nil {
		return err
	}
	a.started = true
	return nil
}
func (a *audioTrack) close() {
	if a.started {
		call(a.client, 11)
		a.started = false
	}
	release(&a.capture)
	release(&a.client)
}

func (a *audioTrack) poll(origin, consumed int64) error {
	for range 128 { // Hard bound even if a driver continually reports packets.
		var count uint32
		if err := check(call(a.capture, 5, uintptr(unsafe.Pointer(&count))), "声音设备不可用"); err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		var data uintptr
		var flags, n uint32
		var device, qpc uint64
		if err := check(call(a.capture, 3, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&device)), uintptr(unsafe.Pointer(&qpc))), "声音采集失败"); err != nil {
			return err
		}
		err := a.accept(data, n, flags, int64(qpc), origin, consumed)
		releaseErr := check(call(a.capture, 4, uintptr(n)), "无法释放声音缓冲")
		if err != nil {
			return err
		}
		if releaseErr != nil {
			return releaseErr
		}
	}
	return errors.New("声音数据持续超载，已停止录制")
}

func (a *audioTrack) accept(data uintptr, n, flags uint32, qpc, origin, consumed int64) error {
	if n > audioCapacity {
		return errors.New("声音缓冲超过限制")
	}
	if flags&4 != 0 || qpc <= 0 {
		return errors.New("声音设备未提供有效时间戳")
	}
	if a.packets > 0 && flags&1 != 0 {
		return errors.New("声音数据发生中断，已停止以避免音画失步")
	}
	a.packets++
	start := (qpc - origin) * 48000 / 10_000_000
	if start+int64(n)-consumed > audioCapacity {
		return errors.New("声音编码落后超过缓冲限制")
	}
	var source []int16
	if flags&2 == 0 {
		if data == 0 {
			return errors.New("声音缓冲无效")
		}
		source = unsafe.Slice((*int16)(ptr(data)), int(n)*2)
	}
	for i := range int(n) {
		frame := start + int64(i)
		if frame < 0 || frame < consumed {
			continue
		}
		j := int(frame % audioCapacity)
		a.tags[j] = frame + 1
		a.pcm[j*2], a.pcm[j*2+1] = 0, 0
		if source != nil {
			a.pcm[j*2], a.pcm[j*2+1] = source[i*2], source[i*2+1]
			for _, sample := range source[i*2 : i*2+2] {
				v := int32(sample)
				if v < 0 {
					v = -v
				}
				a.peak = max(a.peak, v)
			}
		}
	}
	return nil
}

func (a *audioTrack) level() float64 {
	value := min(1, float64(a.peak)*float64(recorder.GainPercent(a.volume))/100/32768)
	a.peak = 0
	return value
}

func mixAudio(tracks []*audioTrack, from int64, frames int, buf []byte) {
	for i := range frames {
		frame := from + int64(i)
		j := int(frame % audioCapacity)
		for channel := range 2 {
			var value int32
			for _, a := range tracks {
				if a.tags[j] == frame+1 {
					value += int32(a.pcm[j*2+channel]) * int32(recorder.GainPercent(a.volume)) / 100
				}
			}
			value = max(-32768, min(32767, value))
			binary.LittleEndian.PutUint16(buf[(i*2+channel)*2:], uint16(int16(value)))
		}
	}
}

type monotonicClock struct{ frequency int64 }

var kernel = windows.NewLazySystemDLL("kernel32.dll")
var queryCounter = kernel.NewProc("QueryPerformanceCounter")

func newClock() (monotonicClock, error) {
	var f int64
	ok, _, _ := kernel.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&f)))
	if ok == 0 || f <= 0 {
		return monotonicClock{}, errors.New("无法读取录制时钟")
	}
	return monotonicClock{f}, nil
}
func (c monotonicClock) now() int64 {
	var v int64
	queryCounter.Call(uintptr(unsafe.Pointer(&v)))
	return v/c.frequency*10_000_000 + (v%c.frequency)*10_000_000/c.frequency
}
