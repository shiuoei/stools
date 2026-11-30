package screen

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"testing"
	"time"
)

// Explicit opt-in: verifies the real GDI path without saving or logging screen pixels.
func TestNativeCaptureSmoke(t *testing.T) {
	if os.Getenv("STOOLS_SCREEN_SMOKE") != "1" {
		t.Skip("set STOOLS_SCREEN_SMOKE=1 for a real desktop capture")
	}
	mon, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("MonitorFromPoint").Call(0, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	img, err := Capture(ctx, Target{ID: int64(mon)})
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() < 1 || img.Bounds().Dy() < 1 {
		t.Fatal("empty screenshot")
	}
}
