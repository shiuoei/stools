// Package ocr runs local PP-OCRv6 models on screenshots.
package ocr

import (
	"errors"
	"image"
)

type Line struct {
	Box  image.Rectangle
	Text string
	// Cuts are estimated horizontal character boundaries, relative to Box.
	Cuts []float32
}

type ComponentState uint8

const (
	Unknown ComponentState = iota
	Missing
	Installed
	Bundled
	Damaged
)

var invalid = errors.New("文字识别组件异常，请重新检查组件或缩小选区")
var ErrMissing = errors.New("请在截图设置的「OCR 与图床」中安装本地文字识别组件")
