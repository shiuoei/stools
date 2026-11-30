package screen

import (
	"context"
	"fmt"
	imagecapture "github.com/shiuoei/stools/internal/capture"
	"image"
	"os"
	"os/exec"
	"path/filepath"
)

func capture(ctx context.Context, target Target) (image.Image, error) {
	dir, err := os.MkdirTemp("", "stools-capture-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "capture.png")
	r := target.Bounds
	region := fmt.Sprintf("%d,%d,%d,%d", r.Min.X, r.Min.Y, r.Dx(), r.Dy())
	if err := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-R", region, path).Run(); err != nil {
		return nil, fmt.Errorf("截屏失败，请在系统设置中允许屏幕录制：%w", err)
	}
	doc, err := imagecapture.Open(path)
	if err != nil {
		return nil, err
	}
	return doc.Snapshot().Render(ctx)
}
