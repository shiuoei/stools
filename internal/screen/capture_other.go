//go:build !windows && !darwin && !linux && !freebsd && !openbsd && !netbsd

package screen

import (
	"context"
	"errors"
	"image"
)

func capture(context.Context, Target) (image.Image, error) {
	return nil, errors.New("当前平台暂不支持截屏，请导入图片")
}
