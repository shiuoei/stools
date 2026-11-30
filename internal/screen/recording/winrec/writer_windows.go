//go:build windows && amd64

package winrec

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

type writer struct {
	object, stream uintptr
	sink           uintptr
	fragmented     bool
	sound          bool
	video, audio   uint32
	w, h           int
}

func newWriter(path string, w, h int, sound bool, fps, bitrate int) (_ *writer, err error) {
	return newContainerWriter(path, w, h, sound, fps, bitrate, false)
}

func newContainerWriter(path string, w, h int, sound bool, fps, bitrate int, fragmented bool) (_ *writer, err error) {
	s := &writer{w: w, h: h, fragmented: fragmented, sound: sound}
	defer func() {
		if err != nil {
			s.close(false)
		}
	}()
	var attrs uintptr
	hr, _, _ := procMFCreateAttributes.Call(uintptr(unsafe.Pointer(&attrs)), 2)
	if err = check(hr, "无法创建编码参数"); err != nil {
		return nil, err
	}
	defer release(&attrs)
	container := &mfContainerMPEG4
	if fragmented {
		container = &mfContainerFMPEG4
	}
	if err = setAttrs(attrs, attr{key: &mfReadwriteHardware, value: 1}, attr{key: &mfTranscodeContainer, guid: container}); err != nil {
		return nil, err
	}
	if fragmented {
		if err = setAttrs(attrs, attr{key: &mfMoovBeforeMdat, value: 1}, attr{key: &mfMinFragmentDuration, value: 10_000_000, wide: true}); err != nil {
			return nil, err
		}
	}
	u, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// MF_OPENMODE_FAIL_IF_EXIST is essential: no existing file is truncated.
	hr, _, _ = procMFCreateFile.Call(3, 1, 0, uintptr(unsafe.Pointer(u)), uintptr(unsafe.Pointer(&s.stream)))
	if err = check(hr, "无法独占创建录制临时文件"); err != nil {
		return nil, err
	}
	if !fragmented {
		hr, _, _ = procMFCreateSinkWriterFromURL.Call(0, s.stream, attrs, uintptr(unsafe.Pointer(&s.object)))
		if err = check(hr, "无法创建 MP4 编码器"); err != nil {
			return nil, err
		}
	}
	common := []attr{
		{key: &mfMTMajorType, guid: &mfMediaTypeVideo},
		{key: &mfMTInterlaceMode, value: 2},
		{key: &mfMTFrameSize, value: uint64(w)<<32 | uint64(h), wide: true},
		{key: &mfMTFrameRate, value: uint64(fps)<<32 | 1, wide: true},
		{key: &mfMTPixelAspectRatio, value: 1<<32 | 1, wide: true},
		{key: &mfMTVideoPrimaries, value: 2},
		{key: &mfMTTransferFunction, value: 5},
		{key: &mfMTYUVMatrix, value: 1},
		{key: &mfMTNominalRange, value: 2},
	}
	out, err := mediaType(append(append([]attr{}, common...), attr{key: &mfMTSubtype, guid: &mfVideoFormatH264}, attr{key: &mfMTAvgBitrate, value: uint64(bitrate)}, attr{key: &mfMTMPEG2Profile, value: 100})...)
	if err != nil {
		return nil, err
	}
	defer release(&out)
	if fragmented {
		err = s.fragmentSink(attrs, out, sound)
	} else {
		err = check(call(s.object, writerAddStream, out, uintptr(unsafe.Pointer(&s.video))), "无法创建 H.264 视频轨")
	}
	if err != nil {
		return nil, err
	}
	in, err := mediaType(append(append([]attr{}, common...), attr{key: &mfMTSubtype, guid: &mfVideoFormatNV12}, attr{key: &mfMTDefaultStride, value: uint64(w)})...)
	if err != nil {
		return nil, err
	}
	defer release(&in)
	if err = check(call(s.object, writerSetInputMediaType, uintptr(s.video), in, 0), "编码器不支持此视频尺寸"); err != nil {
		return nil, err
	}
	if sound {
		if err = s.addAudio(); err != nil {
			return nil, err
		}
	}
	if err = check(call(s.object, writerBeginWriting), "无法开始编码"); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *writer) checkpoint() error {
	if !s.fragmented {
		return nil
	}
	if err := check(call(s.object, 9, uintptr(s.video)), "视频分片收尾失败"); err != nil {
		return err
	}
	if s.sound {
		if err := check(call(s.object, 9, uintptr(s.audio)), "音频分片收尾失败"); err != nil {
			return err
		}
	}
	return check(call(s.stream, 16), "无法刷新录制分片")
}

func (s *writer) addAudio() error {
	out, err := aacOutputType()
	if err != nil {
		return err
	}
	defer release(&out)
	if !s.fragmented {
		err = check(call(s.object, writerAddStream, out, uintptr(unsafe.Pointer(&s.audio))), "无法创建 AAC 音轨")
	}
	if err != nil {
		return err
	}
	in, err := mediaType(attr{key: &mfMTMajorType, guid: &mfMediaTypeAudio}, attr{key: &mfMTSubtype, guid: &mfAudioFormatPCM}, attr{key: &mfMTAudioBitsPerSample, value: 16}, attr{key: &mfMTAudioSampleRate, value: 48000}, attr{key: &mfMTAudioChannels, value: 2}, attr{key: &mfMTAudioBlockAlign, value: 4}, attr{key: &mfMTAudioBytesPerSec, value: 192000})
	if err != nil {
		return err
	}
	defer release(&in)
	return check(call(s.object, writerSetInputMediaType, uintptr(s.audio), in, 0), "无法初始化 AAC 编码")
}

func (s *writer) sample(stream uint32, data []byte, t, d int64) error {
	var buf, sample uintptr
	hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(len(data)), uintptr(unsafe.Pointer(&buf)))
	if err := check(hr, "无法创建编码缓冲"); err != nil {
		return err
	}
	defer release(&buf)
	var p uintptr
	if err := check(call(buf, bufferLock, uintptr(unsafe.Pointer(&p)), 0, 0), "无法写入编码缓冲"); err != nil {
		return err
	}
	copy(unsafe.Slice((*byte)(ptr(p)), len(data)), data)
	if err := check(call(buf, bufferUnlock), "无法解锁编码缓冲"); err != nil {
		return err
	}
	if err := check(call(buf, bufferSetCurrentLength, uintptr(len(data))), "无法设置编码长度"); err != nil {
		return err
	}
	hr, _, _ = procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if err := check(hr, "无法创建媒体样本"); err != nil {
		return err
	}
	defer release(&sample)
	for _, r := range []uintptr{call(sample, sampleAddBuffer, buf), call(sample, sampleSetTime, uintptr(t)), call(sample, sampleSetDuration, uintptr(d))} {
		if err := check(r, "媒体时间戳或缓冲无效"); err != nil {
			return err
		}
	}
	return check(call(s.object, writerWriteSample, uintptr(stream), sample), "无法写入媒体样本")
}

func (s *writer) close(finalize bool) error {
	var err error
	if s.object != 0 && finalize {
		err = check(call(s.object, writerFinalize), "视频封装失败")
	}
	release(&s.object)
	if s.sink != 0 {
		call(s.sink, 11)
		release(&s.sink)
	}
	if s.stream != 0 {
		// Finalize can close the sink's byte stream. Closing our reference
		// again is cleanup, not a second flush of an already closed stream.
		call(s.stream, 17)
		release(&s.stream)
	}
	return err
}

func initializeMedia() error {
	for _, p := range []*windows.LazyProc{procMFStartup, procMFShutdown, procMFCreateFile, procMFCreateAttributes, procMFCreateMediaType, procMFCreateSample, procMFCreateMemoryBuffer, procMFCreateSinkWriterFromURL, roInitialize, roUninitialize, createString, deleteString, activationFactory} {
		if p.Find() != nil {
			return fmt.Errorf("系统缺少录制所需的媒体组件")
		}
	}
	hr, _, _ := procMFStartup.Call(0x20070, 0)
	return check(hr, "无法初始化媒体组件")
}
