//go:build windows && amd64

// Portions adapted from MyGo v0.10.0 plugins/render/sink_windows.go.
// Copyright (c) 2026 MyGo contributors. MIT; see THIRD_PARTY_NOTICES.md.
package winrec

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var mfplat = windows.NewLazySystemDLL("mfplat.dll")
var mfreadwrite = windows.NewLazySystemDLL("mfreadwrite.dll")
var procMFStartup = mfplat.NewProc("MFStartup")
var procMFShutdown = mfplat.NewProc("MFShutdown")
var procMFCreateAttributes = mfplat.NewProc("MFCreateAttributes")
var procMFCreateMediaType = mfplat.NewProc("MFCreateMediaType")
var procMFCreateSample = mfplat.NewProc("MFCreateSample")
var procMFCreateMemoryBuffer = mfplat.NewProc("MFCreateMemoryBuffer")
var procMFCreateFile = mfplat.NewProc("MFCreateFile")
var procMFCreateSinkWriterFromURL = mfreadwrite.NewProc("MFCreateSinkWriterFromURL")

// mfGUID returns the GUID of a Media Foundation format, from its FOURCC
// or D3DFORMAT: {xxxxxxxx-0000-0010-8000-00AA00389B71}.
func mfGUID(fourcc uint32) guid {
	return guid{fourcc, 0, 0x10, [8]byte{0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}}
}

var (
	mfMTMajorType          = guid{0x48eba18e, 0xf8c9, 0x4687, [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mfMTSubtype            = guid{0xf7e34c9a, 0x42e8, 0x4714, [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mfMTAvgBitrate         = guid{0x20332624, 0xfb0d, 0x4d9e, [8]byte{0xbd, 0x0d, 0xcb, 0xf6, 0x78, 0x6c, 0x10, 0x2e}}
	mfMTInterlaceMode      = guid{0xe2724bb8, 0xe676, 0x4806, [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd}}
	mfMTFrameSize          = guid{0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mfMTFrameRate          = guid{0xc459a2e8, 0x3d2c, 0x4e44, [8]byte{0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0}}
	mfMTPixelAspectRatio   = guid{0xc6376a1e, 0x8d0a, 0x4027, [8]byte{0xbe, 0x45, 0x6d, 0x9a, 0x0a, 0xd3, 0x9b, 0xb6}}
	mfMTDefaultStride      = guid{0x644b4e48, 0x1e02, 0x4516, [8]byte{0xb0, 0xeb, 0xc0, 0x1c, 0xa9, 0xd4, 0x9a, 0xc6}}
	mfMTMPEG2Profile       = guid{0xad76a80b, 0x2d5c, 0x4e0b, [8]byte{0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36}}
	mfMTVideoPrimaries     = guid{0xdbfbe4d7, 0x0740, 0x4ee0, [8]byte{0x81, 0x92, 0x85, 0x0a, 0xb0, 0xe2, 0x19, 0x35}}
	mfMTTransferFunction   = guid{0x5fb0fce9, 0xbe5c, 0x4935, [8]byte{0xa8, 0x11, 0xec, 0x83, 0x8f, 0x8e, 0xed, 0x93}}
	mfMTYUVMatrix          = guid{0x3e23d450, 0x2c75, 0x4d25, [8]byte{0xa0, 0x0e, 0xb9, 0x16, 0x70, 0xd1, 0x23, 0x27}}
	mfMTNominalRange       = guid{0xc21b8ee5, 0xb956, 0x4071, [8]byte{0x8d, 0xaf, 0x32, 0x5e, 0xdf, 0x5c, 0xab, 0x11}}
	mfMTAudioBitsPerSample = guid{0xf2deb57f, 0x40fa, 0x4764, [8]byte{0xaa, 0x33, 0xed, 0x4f, 0x2d, 0x1f, 0xf6, 0x69}}
	mfMTAudioSampleRate    = guid{0x5faeeae7, 0x0290, 0x4c31, [8]byte{0x9e, 0x8a, 0xc5, 0x34, 0xf6, 0x8d, 0x9d, 0xba}}
	mfMTAudioChannels      = guid{0x37e48bf5, 0x645e, 0x4c5b, [8]byte{0x89, 0xde, 0xad, 0xa9, 0xe2, 0x9b, 0x69, 0x6a}}
	mfMTAudioBytesPerSec   = guid{0x1aab75c8, 0xcfef, 0x451c, [8]byte{0xab, 0x95, 0xac, 0x03, 0x4b, 0x8e, 0x17, 0x31}}
	mfMTAudioBlockAlign    = guid{0x322de230, 0x9eeb, 0x43bd, [8]byte{0xab, 0x7a, 0xff, 0x41, 0x22, 0x51, 0x54, 0x1d}}
	mfReadwriteHardware    = guid{0xa634a91c, 0x822b, 0x41b9, [8]byte{0xa4, 0x94, 0x4d, 0xe4, 0x64, 0x36, 0x12, 0xb0}}
	mfTranscodeContainer   = guid{0x150ff23f, 0x4abc, 0x478b, [8]byte{0xac, 0x4f, 0xe1, 0x91, 0x6f, 0xba, 0x1c, 0xca}}
	mfContainerMPEG4       = guid{0xdc6cd05d, 0xb9d0, 0x40ef, [8]byte{0xbd, 0x35, 0xfa, 0x62, 0x2c, 0x1a, 0xb2, 0x8a}}
	mfContainerFMPEG4      = guid{0x9ba876f1, 0x419f, 0x4b77, [8]byte{0xa1, 0xe0, 0x35, 0x95, 0x9d, 0x9d, 0x40, 0x04}}
	mfMoovBeforeMdat       = guid{0xf672e3ac, 0xe1e6, 0x4f10, [8]byte{0xb5, 0xec, 0x5f, 0x3b, 0x30, 0x82, 0x88, 0x16}}
	mfMinFragmentDuration  = guid{0xa30b570c, 0x8efd, 0x45e8, [8]byte{0x94, 0xfe, 0x27, 0xc8, 0x4b, 0x5b, 0xdf, 0xf6}}

	mfMediaTypeVideo  = mfGUID(0x73646976) // 'vids'
	mfMediaTypeAudio  = mfGUID(0x73647561) // 'auds'
	mfVideoFormatH264 = mfGUID(0x34363248) // 'H264'
	mfVideoFormatNV12 = mfGUID(0x3231564e) // 'NV12'
	mfAudioFormatAAC  = mfGUID(0x1610)     // WAVE_FORMAT_MPEG_HEAAC
	mfAudioFormatPCM  = mfGUID(1)
)

// The methods of the interfaces, by their places in the vtables.
const (
	attrSetUINT32 = 21
	attrSetUINT64 = 22
	attrSetGUID   = 24

	writerAddStream         = 3
	writerSetInputMediaType = 4
	writerBeginWriting      = 5
	writerWriteSample       = 6
	writerFinalize          = 11

	sampleSetTime     = 36
	sampleSetDuration = 38
	sampleAddBuffer   = 42

	bufferLock             = 3
	bufferUnlock           = 4
	bufferSetCurrentLength = 6
)

// attrs sets attributes of an IMFAttributes: GUID values, uint32s and
// uint64s, by their keys.
type attr struct {
	key   *guid
	guid  *guid
	value uint64
	wide  bool
}

func setAttrs(obj uintptr, as ...attr) error {
	for _, a := range as {
		var hr uintptr
		switch {
		case a.guid != nil:
			hr = call(obj, attrSetGUID, uintptr(unsafe.Pointer(a.key)), uintptr(unsafe.Pointer(a.guid)))
		case a.wide:
			hr = call(obj, attrSetUINT64, uintptr(unsafe.Pointer(a.key)), uintptr(a.value))
		default:
			hr = call(obj, attrSetUINT32, uintptr(unsafe.Pointer(a.key)), uintptr(uint32(a.value)))
		}
		if failed(hr) {
			return fmt.Errorf("媒体属性设置失败 (0x%08X)", uint32(hr))
		}
	}
	return nil
}

func mediaType(as ...attr) (uintptr, error) {
	var t uintptr
	if hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&t))); failed(hr) {
		return 0, fmt.Errorf("无法创建媒体类型 (0x%08X)", uint32(hr))
	}
	if err := setAttrs(t, as...); err != nil {
		release(&t)
		return 0, err
	}
	return t, nil
}
