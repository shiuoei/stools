package app

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

func TestRecordingRegionRequiresAnAcceptedArea(t *testing.T) {
	s := recorder.Source{Width: 1920, Height: 1080}
	for _, p := range []ui.Point{{}, {X: 100, Y: 100}} {
		if _, err := recordingRegion(p, p, 1280, 720, s); err == nil {
			t.Fatal("empty click became a full-screen recording")
		}
	}
	r, err := recordingRegion(ui.Point{X: 1.2, Y: 2.2}, ui.Point{X: 101.8, Y: 102.8}, 1280, 720, s)
	if err != nil {
		t.Fatal(err)
	}
	if r != image.Rect(2, 4, 152, 154) {
		t.Fatalf("crop did not round inward: %v", r)
	}
	if _, err = recordingRegion(ui.Point{X: -1}, ui.Point{X: 10, Y: 10}, 1280, 720, s); err == nil {
		t.Fatal("out-of-source region accepted")
	}
}
