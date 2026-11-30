//go:build windows && amd64

package winrec

import (
	"golang.org/x/sys/windows"
	"unsafe"
)

func aacOutputType() (uintptr, error) {
	return mediaType(attr{key: &mfMTMajorType, guid: &mfMediaTypeAudio}, attr{key: &mfMTSubtype, guid: &mfAudioFormatAAC}, attr{key: &mfMTAudioBitsPerSample, value: 16}, attr{key: &mfMTAudioSampleRate, value: 48000}, attr{key: &mfMTAudioChannels, value: 2}, attr{key: &mfMTAudioBytesPerSec, value: 24000})
}

func (s *writer) fragmentSink(attrs, video uintptr, audio bool) error {
	var audioType uintptr
	if audio {
		var err error
		audioType, err = aacOutputType()
		if err != nil {
			return err
		}
		defer release(&audioType)
	}
	proc := windows.NewLazySystemDLL("mf.dll").NewProc("MFCreateFMPEG4MediaSink")
	if proc.Find() != nil {
		return check(0x80004001, "系统不支持分片 MP4")
	}
	hr, _, _ := proc.Call(s.stream, video, audioType, uintptr(unsafe.Pointer(&s.sink)))
	if err := check(hr, "无法创建分片 MP4 输出"); err != nil {
		return err
	}
	attributesID := iid("{2CD2D921-C447-44A7-A13C-4ADABFC247E3}")
	settings, err := query(s.sink, &attributesID)
	if err != nil {
		return err
	}
	defer release(&settings)
	if err = setAttrs(settings, attr{key: &mfMoovBeforeMdat, value: 1}, attr{key: &mfMinFragmentDuration, value: 10_000_000, wide: true}); err != nil {
		return err
	}
	hr, _, _ = mfreadwrite.NewProc("MFCreateSinkWriterFromMediaSink").Call(s.sink, attrs, uintptr(unsafe.Pointer(&s.object)))
	if err = check(hr, "无法初始化分片编码器"); err != nil {
		return err
	}
	s.video = 0
	s.audio = 1
	return nil
}
