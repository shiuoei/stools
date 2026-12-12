package app

import (
	"bytes"
	"github.com/shiuoei/stools/resources"
	"image/png"
	"testing"
	"time"
)

func TestNativeUpdaterScheduleAndTrayIcon(t *testing.T) {
	opts := nativeUpdaterOptions()
	if opts.Interval != 24*time.Hour || opts.DisableAutomaticChecks || opts.Language != "zh-CN" {
		t.Fatal("unexpected native updater options")
	}
	icon, err := trayIcon(resources.Icon)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(icon))
	if err != nil || cfg.Width != 32 || cfg.Height != 32 {
		t.Fatal("tray icon must be 32 pixels")
	}
}
