package cutout

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"strconv"

	_ "golang.org/x/image/bmp"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

func Decode(ctx context.Context, r io.Reader) (*image.NRGBA, error) {
	const limit = 32 << 20
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || len(b) > limit {
		return nil, errors.New("无法读取图片或超过 32 MiB")
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || (kind != "png" && kind != "jpeg" && kind != "bmp" && kind != "webp") {
		return nil, errors.New("请选择 PNG、JPEG、BMP 或静态 WebP 图片")
	}
	if kind == "png" && animatedPNG(b) || kind == "webp" && len(b) > 20 && string(b[12:16]) == "VP8X" && b[20]&2 != 0 {
		return nil, errors.New("请先将动图转换为静态图片")
	}
	if !validSize(image.Rect(0, 0, cfg.Width, cfg.Height)) {
		return nil, errors.New("图片不能超过 2400 万像素")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil || src.Bounds().Size() != image.Pt(cfg.Width, cfg.Height) {
		return nil, errors.New("图片解码失败")
	}
	if kind == "jpeg" {
		if v := jpegOrientation(b); v > 1 {
			return orient(ctx, src, v)
		}
	}
	if img, ok := src.(*image.NRGBA); ok {
		return img, ctx.Err()
	}
	dst := image.NewNRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
	return dst, ctx.Err()
}

func Preview(img *image.NRGBA) *image.NRGBA {
	b := img.Rect
	side := max(b.Dx(), b.Dy())
	if side <= 1024 {
		return img
	}
	dst := image.NewNRGBA(image.Rect(0, 0, max(1, b.Dx()*1024/side), max(1, b.Dy()*1024/side)))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

func animatedPNG(b []byte) bool {
	if len(b) < 8 {
		return false
	}
	for b = b[8:]; len(b) >= 12; {
		n := uint64(binary.BigEndian.Uint32(b)) + 12
		if n > uint64(len(b)) {
			break
		}
		switch string(b[4:8]) {
		case "acTL":
			return true
		case "IDAT":
			return false
		}
		b = b[n:]
	}
	return false
}

func ParseColor(s string) (color.RGBA, error) {
	if len(s) == 7 && s[0] == '#' {
		s = s[1:]
	}
	if n, e := strconv.ParseUint(s, 16, 24); len(s) == 6 && e == nil {
		return color.RGBA{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n), A: 255}, nil
	}
	return color.RGBA{}, errors.New("请输入六位十六进制颜色，例如 #336699")
}
