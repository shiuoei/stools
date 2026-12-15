// Package cutout prepares local segmentation inputs and composites soft masks.
package cutout

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
)

type Model string

const (
	ISNet    Model = "isnet-general-use"
	U2Net    Model = "u2net"
	U2NetP   Model = "u2netp"
	BiRefNet Model = "birefnet"
)

func (m Model) Side() int {
	switch m {
	case ISNet, BiRefNet:
		return 1024
	case U2Net, U2NetP:
		return 320
	}
	return 0
}

func validSize(b image.Rectangle) bool {
	return !b.Empty() && b.Dx() <= 24000000/b.Dy()
}

// Input uses NCHW layout. Hidden RGB must not affect the prediction.
func Input(ctx context.Context, src image.Image, model Model) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	n := model.Side()
	if n == 0 || !validSize(src.Bounds()) {
		return nil, errors.New("不支持的模型或图片尺寸")
	}
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.Gray{128}), image.Point{}, draw.Src)
	// Kernel scaling allocates a scratch buffer proportional to side × source
	// height. Keep very tall and panoramic inputs within the same memory budget.
	var scaler xdraw.Scaler = xdraw.BiLinear
	if max(src.Bounds().Dx(), src.Bounds().Dy()) > 8192 {
		scaler = xdraw.ApproxBiLinear
	}
	scaler.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	peak := byte(1)
	for i, v := range dst.Pix {
		if i%4 != 3 {
			peak = max(peak, v)
		}
	}
	mean := [3]float32{0.485, 0.456, 0.406}
	std := [3]float32{0.229, 0.224, 0.225}
	if model == ISNet {
		mean = [3]float32{0.5, 0.5, 0.5}
		std = [3]float32{1, 1, 1}
	}
	if model == BiRefNet {
		peak = 255
	}
	out := make([]float32, 3*n*n)
	for c := range 3 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for i := range n * n {
			out[c*n*n+i] = (float32(dst.Pix[4*i+c])/float32(peak) - mean[c]) / std[c]
		}
	}
	return out, ctx.Err()
}

// Mask rejects malformed probabilities. Do not amplify weak noise in a flat prediction.
func Mask(ctx context.Context, model Model, values []float32, size image.Point) (*image.Gray, error) {
	n := model.Side()
	if n == 0 || len(values) != n*n || !validSize(image.Rectangle{Max: size}) {
		return nil, errors.New("抠图尺寸错误")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lo, hi := float32(1), float32(0)
	for _, v := range values {
		if !(v >= 0 && v <= 1) {
			return nil, errors.New("抠图结果无效")
		}
		lo = min(lo, v)
		hi = max(hi, v)
	}
	if hi-lo < 0.1 || model == BiRefNet {
		lo, hi = 0, 1
	}
	small := image.NewGray(image.Rect(0, 0, n, n))
	for i, v := range values {
		small.Pix[i] = uint8(math.Round(float64((v-lo)/(hi-lo)) * 255))
	}
	dst := image.NewGray(image.Rectangle{Max: size})
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), small, small.Bounds(), draw.Src, nil)
	return dst, ctx.Err()
}

// Composite returns a new image. A nil background preserves transparency.
func Composite(ctx context.Context, src *image.NRGBA, mask *image.Gray, bg *color.RGBA) (*image.NRGBA, error) {
	size := src.Bounds().Size()
	if size != mask.Bounds().Size() || !validSize(src.Bounds()) {
		return nil, errors.New("图片与蒙版尺寸不匹配")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dst := image.NewNRGBA(image.Rectangle{Max: size})
	for y := 0; y < size.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < size.X; x++ {
			c := src.NRGBAAt(x+src.Rect.Min.X, y+src.Rect.Min.Y)
			a := (int(c.A)*int(mask.GrayAt(x+mask.Rect.Min.X, y+mask.Rect.Min.Y).Y) + 127) / 255
			c.A = uint8(a)
			if bg != nil {
				mix := func(p, q byte) byte { return byte((int(p)*a + int(q)*(255-a) + 127) / 255) }
				c = color.NRGBA{R: mix(c.R, bg.R), G: mix(c.G, bg.G), B: mix(c.B, bg.B), A: 255}
			} else if a == 0 {
				c = color.NRGBA{}
			}
			dst.SetNRGBA(x, y, c)
		}
	}
	return dst, nil
}
