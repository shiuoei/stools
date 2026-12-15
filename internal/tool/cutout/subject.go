package cutout

import (
	"context"
	"errors"
	"image"
	"image/draw"

	xdraw "golang.org/x/image/draw"
)

// Adjust always starts from the original prediction. A selected component
// retains its soft alpha fringe, and switching back is lossless.
func Adjust(ctx context.Context, mask *image.Gray, point *image.Point, tight bool) (*image.Gray, error) {
	if point == nil && !tight {
		return mask, ctx.Err()
	}
	b := mask.Bounds()
	if !validSize(b) {
		return nil, errors.New("无效的蒙版")
	}
	dst := image.NewGray(b)
	if point != nil {
		if !point.In(b) {
			return nil, errors.New("请在主体内点击")
		}
		// Bound the flood-fill queue even for 24 MP inputs.
		side := max(1024, b.Dx(), b.Dy())
		w, h := max(1, b.Dx()*1024/side), max(1, b.Dy()*1024/side)
		small := image.NewGray(image.Rect(0, 0, w, h))
		xdraw.ApproxBiLinear.Scale(small, small.Rect, mask, b, draw.Src, nil)
		k := (point.Y-b.Min.Y)*h/b.Dy()*w + (point.X-b.Min.X)*w/b.Dx()
		const threshold = 96
		if small.Pix[k] < threshold {
			return nil, errors.New("此处没有识别到主体，请点击主体内部")
		}
		region := image.NewGray(small.Rect)
		region.Pix[k] = 255
		queue := make([]int, 1, w*h)
		queue[0] = k
		// Grow through foreground first, then follow low-confidence edge pixels
		// only a short distance without crossing into another foreground island.
		start := 0
		for pass := 0; pass <= max(1, max(w, h)/100); pass++ {
			end := len(queue)
			for i := start; i < end; i++ {
				if i%4096 == 0 && ctx.Err() != nil {
					return nil, ctx.Err()
				}
				x, y := queue[i]%w, queue[i]/w
				for yy := max(0, y-1); yy <= min(h-1, y+1); yy++ {
					for xx := max(0, x-1); xx <= min(w-1, x+1); xx++ {
						j := yy*w + xx
						if region.Pix[j] != 0 || (small.Pix[j] >= threshold) != (pass == 0) {
							continue
						}
						region.Pix[j] = 255
						queue = append(queue, j)
						if pass == 0 {
							end++
						}
					}
				}
			}
			if pass != 0 {
				start = end
			}
		}
		xdraw.ApproxBiLinear.Scale(dst, b, region, region.Rect, draw.Src, nil)
	}
	for y := range b.Dy() {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for x := range b.Dx() {
			i := y*dst.Stride + x
			v := int(mask.Pix[y*mask.Stride+x])
			if tight {
				v = max(0, v-32) * 255 / 223
			}
			if point != nil {
				v = (v*int(dst.Pix[i]) + 127) / 255
			}
			dst.Pix[i] = byte(v)
		}
	}
	return dst, nil
}
