//go:build windows && amd64

package winrec

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

var taskFree = ole.NewProc("CoTaskMemFree")
var variantClear = ole.NewProc("PropVariantClear")
var endpointID = iid("{1BE09788-6894-4089-8586-9A2A6C265AC5}")

func audioEnumerator() (uintptr, error) {
	var en uintptr
	hr, _, _ := coCreate.Call(uintptr(unsafe.Pointer(&enumeratorClass)), 0, 1, uintptr(unsafe.Pointer(&enumeratorID)), uintptr(unsafe.Pointer(&en)))
	return en, check(hr, "无法枚举声音设备")
}

func audioDevice(en uintptr, loopback bool, id string) (uintptr, error) {
	var device uintptr
	flow := uintptr(1)
	if loopback {
		flow = 0
	}
	if id == "" {
		if err := check(call(en, 4, flow, 0, uintptr(unsafe.Pointer(&device))), "没有可用的默认声音设备"); err != nil {
			return 0, err
		}
	} else {
		u, err := windows.UTF16PtrFromString(id)
		if err != nil {
			return 0, errors.New("声音设备标识无效")
		}
		if err = check(call(en, 5, uintptr(unsafe.Pointer(u)), uintptr(unsafe.Pointer(&device))), "所选声音设备已不可用，请刷新设备"); err != nil {
			return 0, err
		}
	}
	// Verify flow even for explicit IDs: never capture a different kind of endpoint.
	ep, err := query(device, &endpointID)
	if err == nil {
		var actual uint32
		err = check(call(ep, 3, uintptr(unsafe.Pointer(&actual))), "无法核验声音设备类型")
		if err == nil && uintptr(actual) != flow {
			err = errors.New("所选声音设备类型不匹配")
		}
		release(&ep)
	}
	if err != nil {
		release(&device)
		return 0, err
	}
	return device, nil
}

func deviceIdentity(device uintptr) (string, error) {
	var p *uint16
	if err := check(call(device, 5, uintptr(unsafe.Pointer(&p))), "无法读取声音设备标识"); err != nil {
		return "", err
	}
	if p == nil {
		return "", errors.New("声音设备标识为空")
	}
	defer taskFree.Call(uintptr(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p), nil
}

func deviceName(device uintptr) string {
	var store uintptr
	if failed(call(device, 4, 0, uintptr(unsafe.Pointer(&store)))) {
		return "声音设备"
	}
	defer release(&store)
	key := struct {
		Fmt guid
		PID uint32
	}{iid("{A45C254E-DF1C-4EFD-8020-67D146A850E0}"), 14}
	// PROPVARIANT is 24 bytes with its pointer union at offset 8 on amd64.
	var value struct {
		Type     uint16
		Reserved [3]uint16
		Text     *uint16
		Tail     uint64
	}
	hr := call(store, 5, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&value)))
	defer variantClear.Call(uintptr(unsafe.Pointer(&value)))
	if failed(hr) || value.Type != 31 || value.Text == nil {
		return "声音设备"
	}
	return windows.UTF16PtrToString(value.Text)
}

// AudioDevices only reads endpoint metadata; it never starts capture.
func AudioDevices(ctx context.Context) ([]recorder.AudioDevice, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := roInitialize.Call(1)
	if err := check(hr, "无法初始化声音设备列表"); err != nil {
		return nil, err
	}
	defer roUninitialize.Call()
	en, err := audioEnumerator()
	if err != nil {
		return nil, err
	}
	defer release(&en)
	var rows []recorder.AudioDevice
	for flow := range 2 {
		var collection uintptr
		if err = check(call(en, 3, uintptr(flow), 1, uintptr(unsafe.Pointer(&collection))), "无法读取声音设备列表"); err != nil {
			return nil, err
		}
		err = func() error {
			defer release(&collection)
			var count uint32
			if err := check(call(collection, 3, uintptr(unsafe.Pointer(&count))), "无法读取声音设备数量"); err != nil {
				return err
			}
			if count > 256 {
				return errors.New("声音设备数量超过限制")
			}
			for i := range count {
				if err := ctx.Err(); err != nil {
					return err
				}
				var device uintptr
				if failed(call(collection, 4, uintptr(i), uintptr(unsafe.Pointer(&device)))) {
					continue
				}
				id, e := deviceIdentity(device)
				name := deviceName(device)
				release(&device)
				if e != nil || id == "" || len(id) > 4096 {
					continue
				}
				if name == "" {
					name = fmt.Sprintf("声音设备 %d", i+1)
				}
				rows = append(rows, recorder.AudioDevice{ID: id, Name: name, Input: flow == 1})
			}
			return nil
		}()
		if err != nil {
			return nil, err
		}
	}
	return rows, ctx.Err()
}
