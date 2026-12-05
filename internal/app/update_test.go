package app

import (
	"bytes"
	"image/png"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeUpdaterScheduleAndTrayIcon(t *testing.T) {
	opts := nativeUpdaterOptions()
	if opts.Interval != 24*time.Hour || opts.DisableAutomaticChecks || opts.Language != "zh-CN" {
		t.Fatal("unexpected native updater options")
	}
	icon, err := updateTrayIcon(filepath.Join("..", "..", "resources", "icon.png"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(icon))
	if err != nil || cfg.Width != 32 || cfg.Height != 32 {
		t.Fatal("tray icon must be 32 pixels")
	}
}
