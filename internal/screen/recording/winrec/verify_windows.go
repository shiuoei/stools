//go:build windows && amd64

package winrec

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func checkStorage(directory string, reserve uint64) error {
	u, err := windows.UTF16PtrFromString(directory)
	if err != nil {
		return errors.New("输出目录无效")
	}
	var available, total, free uint64
	if windows.GetDiskFreeSpaceEx(u, &available, &total, &free) != nil {
		return errors.New("无法检查输出目录剩余空间")
	}
	if available < reserve {
		return errors.New("存储空间不足，录制已停止以预留封装空间")
	}
	return nil
}

// Verify an actually decodable video sample before committing the final name.
// The reader is released before the retained-root rename (Windows file sharing).
func verifyVideo(path string, w, h int) error {
	proc := mfreadwrite.NewProc("MFCreateSourceReaderFromURL")
	u, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return errors.New("录制文件路径无效")
	}
	var reader uintptr
	hr, _, _ := proc.Call(uintptr(unsafe.Pointer(u)), 0, uintptr(unsafe.Pointer(&reader)))
	if err = check(hr, "录制文件无法读取"); err != nil {
		return err
	}
	defer release(&reader)
	in, err := mediaType(attr{key: &mfMTMajorType, guid: &mfMediaTypeVideo}, attr{key: &mfMTSubtype, guid: &mfVideoFormatNV12})
	if err != nil {
		return err
	}
	defer release(&in)
	const firstVideo = 0xFFFFFFFC
	if err = check(call(reader, 7, firstVideo, 0, in), "录制视频无法解码"); err != nil {
		return err
	}
	var media uintptr
	if err = check(call(reader, 6, firstVideo, uintptr(unsafe.Pointer(&media))), "无法读取视频尺寸"); err != nil {
		return err
	}
	defer release(&media)
	var dimensions uint64
	if err = check(call(media, 8, uintptr(unsafe.Pointer(&mfMTFrameSize)), uintptr(unsafe.Pointer(&dimensions))), "视频尺寸无效"); err != nil {
		return err
	}
	if uint32(dimensions>>32) != uint32(w) || uint32(dimensions) != uint32(h) {
		return errors.New("视频输出尺寸与选区不一致")
	}
	for range 100 {
		var stream, flags uint32
		var stamp int64
		var sample uintptr
		if err = check(call(reader, 9, firstVideo, 0, uintptr(unsafe.Pointer(&stream)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&stamp)), uintptr(unsafe.Pointer(&sample))), "视频样本无法解码"); err != nil {
			return err
		}
		if sample != 0 {
			release(&sample)
			return nil
		}
		if flags&2 != 0 {
			break
		}
	}
	return errors.New("录制文件中没有有效视频帧")
}
