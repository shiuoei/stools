//go:build windows && amd64

package winrec

import (
	"context"
	"errors"
	"runtime"
	"time"
	"unsafe"

	"github.com/shiuoei/stools/internal/fileops"
	"github.com/shiuoei/stools/internal/tool/recorder"
	"golang.org/x/sys/windows"
)

// Recover never repairs in place. The caller owns the private destination and
// exports it only after both supported tracks decode completely to EOS.
func Recover(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
	if err := c.ValidateRecovery(); err != nil {
		return err
	}
	emit(recorder.Event{State: "recovering"})
	if err := fileops.RecoverRecordingPrefix(ctx, c.RecoverSource, c.Output, func(done, total int64) { emit(recorder.Event{State: "recovering", Copied: done, Total: total}) }); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializeMedia(); err != nil {
		return err
	}
	defer procMFShutdown.Call()
	hr, _, _ := roInitialize.Call(1)
	if err := check(hr, "无法初始化恢复核验"); err != nil {
		return err
	}
	defer roUninitialize.Call()
	count, end, width, height, err := verifyRecoveredTrack(ctx, c.Output, false, emit)
	if err != nil {
		return err
	}
	if _, _, _, _, err = verifyRecoveredTrack(ctx, c.Output, true, emit); err != nil {
		return err
	}
	emit(recorder.Event{State: "completed", Path: c.Output, Frames: count, Elapsed: time.Duration(end) * 100, Width: width, Height: height, Warning: "已恢复完整分片，末尾未完成内容可能丢失"})
	return nil
}

func verifyRecoveredTrack(ctx context.Context, path string, audio bool, emit func(recorder.Event)) (count uint64, end int64, width, height int, err error) {
	u, e := windows.UTF16PtrFromString(path)
	if e != nil {
		err = e
		return
	}
	var reader uintptr
	hr, _, _ := mfreadwrite.NewProc("MFCreateSourceReaderFromURL").Call(uintptr(unsafe.Pointer(u)), 0, uintptr(unsafe.Pointer(&reader)))
	if err = check(hr, "恢复文件无法读取"); err != nil {
		return
	}
	defer release(&reader)
	stream := uintptr(0xFFFFFFFC)
	major, subtype, encoded := &mfMediaTypeVideo, &mfVideoFormatNV12, &mfVideoFormatH264
	if audio {
		stream = 0xFFFFFFFD
		major, subtype, encoded = &mfMediaTypeAudio, &mfAudioFormatPCM, &mfAudioFormatAAC
	}
	var native uintptr
	hr = call(reader, 5, stream, 0, uintptr(unsafe.Pointer(&native)))
	if audio && uint32(hr) == 0xC00D36B3 {
		return
	} // MF_E_INVALIDSTREAMNUMBER: no audio track.
	if err = check(hr, "恢复文件轨道信息无效"); err != nil {
		return
	}
	defer release(&native)
	var format guid
	if err = check(call(native, 10, uintptr(unsafe.Pointer(&mfMTSubtype)), uintptr(unsafe.Pointer(&format))), "恢复格式无效"); err != nil {
		return
	}
	if format != *encoded {
		err = errors.New("仅支持 STools 的 H.264 / AAC 分片录像")
		return
	}
	if !audio {
		var dimensions uint64
		if err = check(call(native, 8, uintptr(unsafe.Pointer(&mfMTFrameSize)), uintptr(unsafe.Pointer(&dimensions))), "恢复尺寸无效"); err != nil {
			return
		}
		width, height = int(dimensions>>32), int(uint32(dimensions))
		if width < 2 || height < 2 || width > 8192 || height > 8192 || int64(width)*int64(height) > 24_000_000 {
			err = errors.New("恢复视频尺寸超过限制")
			return
		}
	} else {
		var channels, rate uint32
		if failed(call(native, 7, uintptr(unsafe.Pointer(&mfMTAudioChannels)), uintptr(unsafe.Pointer(&channels)))) || failed(call(native, 7, uintptr(unsafe.Pointer(&mfMTAudioSampleRate)), uintptr(unsafe.Pointer(&rate)))) || channels != 2 || rate != 48000 {
			err = errors.New("恢复仅支持 48 kHz 立体声 AAC")
			return
		}
	}
	if err = check(call(reader, 4, 0xFFFFFFFE, 0), "无法选择恢复轨道"); err != nil {
		return
	}
	if err = check(call(reader, 4, stream, 1), "无法选择恢复轨道"); err != nil {
		return
	}
	media, e := mediaType(attr{key: &mfMTMajorType, guid: major}, attr{key: &mfMTSubtype, guid: subtype})
	if e != nil {
		err = e
		return
	}
	defer release(&media)
	if err = check(call(reader, 7, stream, 0, media), "恢复轨道无法解码"); err != nil {
		return
	}
	last := time.Now()
	var previous int64
	for {
		if err = ctx.Err(); err != nil {
			return
		}
		var actual, flags uint32
		var stamp int64
		var sample uintptr
		hr = call(reader, 9, stream, 0, uintptr(unsafe.Pointer(&actual)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&stamp)), uintptr(unsafe.Pointer(&sample)))
		if err = check(hr, "恢复文件存在无法解码的片段"); err != nil {
			return
		}
		if sample != 0 {
			var duration int64
			err = check(call(sample, 37, uintptr(unsafe.Pointer(&duration))), "恢复时间轴无效")
			release(&sample)
			if err != nil {
				return
			}
			if duration <= 0 || stamp < -10_000_000 || count > 0 && stamp < previous {
				err = errors.New("恢复时间轴无效")
				return
			}
			previous = stamp
			end = stamp + duration
			count++
		}
		if time.Since(last) > 200*time.Millisecond {
			emit(recorder.Event{State: "recovering", Frames: count})
			last = time.Now()
		}
		if flags&2 != 0 {
			if count == 0 {
				err = errors.New("恢复文件中没有完整媒体样本")
			}
			return
		}
	}
}
