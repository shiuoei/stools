package cutout

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
)

// jpegOrientation reads only IFD0's inline SHORT orientation. Ignore invalid
// metadata without letting an offset escape its own APP1 segment.
func jpegOrientation(b []byte) uint16 {
	if len(b) < 2 || b[0] != 255 || b[1] != 216 {
		return 1
	}
	b = b[2:]
	for len(b) >= 4 && b[0] == 255 {
		if b[1] == 255 {
			b = b[1:]
			continue
		}
		if b[1] == 218 || b[1] == 217 {
			break
		}
		size := int(binary.BigEndian.Uint16(b[2:]))
		if size < 2 || size > len(b)-2 {
			break
		}
		p := b[4 : 2+size]
		if b[1] == 225 && bytes.HasPrefix(p, []byte("Exif\x00\x00")) && len(p) >= 14 {
			p = p[6:]
			var order binary.ByteOrder
			switch string(p[:2]) {
			case "II":
				order = binary.LittleEndian
			case "MM":
				order = binary.BigEndian
			default:
				return 1
			}
			if order.Uint16(p[2:]) != 42 {
				return 1
			}
			off := order.Uint32(p[4:])
			if off < 8 || uint64(off)+2 > uint64(len(p)) {
				return 1
			}
			n := order.Uint16(p[off:])
			entries := p[off+2:]
			for n > 0 && len(entries) >= 12 {
				if order.Uint16(entries) == 274 && order.Uint16(entries[2:]) == 3 && order.Uint32(entries[4:]) == 1 {
					if v := order.Uint16(entries[8:]); v >= 1 && v <= 8 {
						return v
					}
				}
				n--
				entries = entries[12:]
			}
		}
		b = b[2+size:]
	}
	return 1
}

func orient(ctx context.Context, src image.Image, orientation uint16) (*image.NRGBA, error) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	width, height := w, h
	if orientation >= 5 {
		width, height = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range h {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		for x := range w {
			u, v := x, y
			switch orientation {
			case 2:
				u = w - 1 - x
			case 3:
				u, v = w-1-x, h-1-y
			case 4:
				v = h - 1 - y
			case 5:
				u, v = y, x
			case 6:
				u, v = h-1-y, x
			case 7:
				u, v = h-1-y, w-1-x
			case 8:
				u, v = y, w-1-x
			}
			dst.Set(u, v, src.At(src.Bounds().Min.X+x, src.Bounds().Min.Y+y))
		}
	}
	return dst, ctx.Err()
}
