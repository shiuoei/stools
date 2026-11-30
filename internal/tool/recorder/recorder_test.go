package recorder

import (
	"bytes"
	"encoding/binary"
	"image"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanCropStaysInsideAcceptedRegion(t *testing.T) {
	c := Config{Source: Source{Kind: "monitor", Handle: 1, Width: 1920, Height: 1080}, Crop: image.Rect(3, 5, 104, 108), FPS: 30, Output: filepath.Join(t.TempDir(), "video.mp4")}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	r, err := c.Rectangle()
	if err != nil {
		t.Fatal(err)
	}
	if r != image.Rect(3, 5, 103, 107) || !r.In(c.Crop) {
		t.Fatalf("unexpected crop %v", r)
	}
	for _, r := range []image.Rectangle{image.Rect(-1, 0, 100, 100), image.Rect(1900, 1000, 2000, 1100), image.Rect(0, 0, 1, 10)} {
		c.Crop = r
		if c.Validate() == nil {
			t.Fatalf("accepted invalid crop %v", r)
		}
	}
}

func TestAudioDeviceIDsAreBounded(t *testing.T) {
	for _, id := range []string{"bad\x00id", strings.Repeat("x", 4097)} {
		if (Config{SystemDevice: id}).ValidateAudio() == nil {
			t.Fatal("accepted invalid device ID")
		}
	}
	if err := (Config{SystemDevice: "{endpoint-id}", MicrophoneDevice: ""}).ValidateAudio(); err != nil {
		t.Fatal(err)
	}
}

func TestRecordingQualityFrameRateAndVolumeValidation(t *testing.T) {
	c := Config{Source: Source{Kind: "monitor", Handle: 1, Width: 1920, Height: 1080}, FPS: 30, Output: filepath.Join(t.TempDir(), "video.mp4")}
	for _, fps := range []int{30, 60} {
		c.FPS = fps
		previous := 0
		for _, quality := range []string{"compact", "balanced", "high"} {
			c.Quality = quality
			value, err := c.Bitrate()
			if err != nil || value <= previous {
				t.Fatal("preset failed to increase bitrate")
			}
			previous = value
		}
	}
	c.FPS = 25
	if c.Validate() == nil {
		t.Fatal("unsupported frame rate accepted")
	}
	c.FPS = 60
	c.Quality = "unknown"
	if c.Validate() == nil {
		t.Fatal("unknown preset accepted")
	}
	c.Quality = "balanced"
	full, _ := c.Bitrate()
	c.Crop = image.Rect(0, 0, 320, 180)
	cropped, err := c.Bitrate()
	if err != nil || cropped >= full {
		t.Fatal("crop retained full-monitor bitrate")
	}
	for _, percent := range []int{-1, 201} {
		c.SystemVolume = &percent
		if c.Validate() == nil {
			t.Fatal("out-of-range volume accepted")
		}
	}
	mute := 0
	c.SystemVolume = &mute
	if c.Validate() != nil || GainPercent(c.SystemVolume) != 0 || GainPercent(nil) != 100 {
		t.Fatal("mute confused with default volume")
	}
}

func TestProtocolBoundsAndTruncation(t *testing.T) {
	var b bytes.Buffer
	want := Message{Command: "stop"}
	if err := WriteMessage(&b, want); err != nil {
		t.Fatal(err)
	}
	data := bytes.Clone(b.Bytes())
	got, err := ReadMessage(&b)
	if err != nil || got.Command != "stop" {
		t.Fatalf("roundtrip: %v %v", got, err)
	}
	for n := range len(data) {
		if _, err = ReadMessage(bytes.NewReader(data[:n])); err == nil {
			t.Fatalf("accepted prefix length %d", n)
		}
	}
	var header [4]byte
	binary.LittleEndian.PutUint32(header[:], MaxMessageBytes+1)
	if _, err = ReadMessage(bytes.NewReader(header[:])); err == nil {
		t.Fatal("accepted oversized message")
	}
	bad := []byte(`{"version":1,"command":"stop","unexpected":true}`)
	b.Reset()
	binary.Write(&b, binary.LittleEndian, uint32(len(bad)))
	b.Write(bad)
	if _, err = ReadMessage(&b); err == nil {
		t.Fatal("accepted unknown field")
	}
	if err = WriteMessage(zeroWriter{}, want); err != io.ErrShortWrite {
		t.Fatalf("short write: %v", err)
	}
}

type zeroWriter struct{}

func (zeroWriter) Write([]byte) (int, error) { return 0, nil }
