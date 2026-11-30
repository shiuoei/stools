//go:build linux || freebsd || openbsd || netbsd

package screen

import (
	"context"
	"errors"
	"github.com/kbinani/screenshot"
	"image"
)

func capture(ctx context.Context, target Target) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r := target.Bounds
	if r.Empty() || int64(r.Dx())*int64(r.Dy()) > 24_000_000 {
		return nil, errors.New("显示器尺寸无效")
	}
	img, err := screenshot.CaptureRect(r)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return img, nil
}
