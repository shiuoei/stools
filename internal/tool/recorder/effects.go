package recorder

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	ModControl = 1 << iota
	ModShift
	ModAlt
	ModWindows
)

// ShortcutLabel deliberately excludes ordinary typing, Shift-only typing and
// unknown keys. It never translates scan codes, keyboard layouts or text.
func ShortcutLabel(modifiers int, key uint32) string {
	var keyName string
	switch {
	case key >= 'A' && key <= 'Z', key >= '0' && key <= '9':
		keyName = string(rune(key))
	case key >= 0x70 && key <= 0x87:
		keyName = fmt.Sprintf("F%d", key-0x70+1)
	default:
		keyName = map[uint32]string{8: "Backspace", 9: "Tab", 13: "Enter", 27: "Esc", 32: "Space", 33: "PageUp", 34: "PageDown", 35: "End", 36: "Home", 37: "Left", 38: "Up", 39: "Right", 40: "Down", 45: "Insert", 46: "Delete"}[key]
	}
	if keyName == "" || modifiers&(ModControl|ModAlt|ModWindows) == 0 && (key < 0x70 || key > 0x87) {
		return ""
	}
	prefix := ""
	for _, m := range []struct {
		bit  int
		name string
	}{{ModControl, "Ctrl"}, {ModShift, "Shift"}, {ModAlt, "Alt"}, {ModWindows, "Win"}} {
		if modifiers&m.bit != 0 {
			prefix += m.name + "+"
		}
	}
	return prefix + keyName
}

type clickEffect struct {
	point image.Point
	right bool
	at    time.Duration
}

// Effects is a bounded, helper-local animation timeline. No input events are
// transmitted to the UI, logged, or persisted outside user-requested video.
type Effects struct {
	clicks [8]clickEffect
	count  int
	label  string
	until  time.Duration
	tile   *image.NRGBA
}

func (e *Effects) Click(point image.Point, right bool, at time.Duration) {
	if e.count == len(e.clicks) {
		copy(e.clicks[:], e.clicks[1:])
		e.count--
	}
	e.clicks[e.count] = clickEffect{point: point, right: right, at: at}
	e.count++
}

func (e *Effects) Key(modifiers int, key uint32, at time.Duration) {
	label := ShortcutLabel(modifiers, key)
	if label == "" {
		return
	}
	if label != e.label {
		e.label = label
		e.tile = image.NewNRGBA(image.Rect(0, 0, len(label)*7+16, 25))
		draw.Draw(e.tile, e.tile.Bounds(), image.NewUniform(color.NRGBA{R: 18, G: 18, B: 20, A: 225}), image.Point{}, draw.Src)
		d := font.Drawer{Dst: e.tile, Src: image.White, Face: basicfont.Face7x13, Dot: fixed.P(8, 17)}
		d.DrawString(label)
	}
	e.until = at + 2500*time.Millisecond
}

// Draw changes only the already cropped NV12 output. Capture pixels remain
// untouched, so cached frames cannot accumulate or retain expired effects.
func (e *Effects) Draw(dst []byte, width, height int, at time.Duration) {
	if width < 2 || height < 2 || width%2 != 0 || height%2 != 0 || int64(width)*int64(height)*3/2 > int64(len(dst)) {
		return
	}
	remaining := 0
	for i := range e.count {
		click := e.clicks[i]
		age := at - click.at
		if age < 0 || age > 600*time.Millisecond {
			continue
		}
		e.clicks[remaining] = click
		remaining++
		radius := 8 + int(age*20/(600*time.Millisecond))
		alpha := uint8(220 * (600*time.Millisecond - age) / (600 * time.Millisecond))
		ink := color.NRGBA{R: 0, G: 122, B: 255, A: alpha}
		if click.right {
			ink.R, ink.G, ink.B = 255, 149, 0
		}
		bounds := image.Rect(click.point.X-radius-1, click.point.Y-radius-1, click.point.X+radius+2, click.point.Y+radius+2)
		blendNV12(dst, width, height, bounds, func(x, y int) color.NRGBA {
			dx, dy := x-click.point.X, y-click.point.Y
			distance := dx*dx + dy*dy
			c := ink
			if distance > radius*radius {
				c.A = 0
			} else if distance < (radius-3)*(radius-3) {
				c.A /= 4
			}
			return c
		})
	}
	e.count = remaining
	if e.tile == nil || at >= e.until {
		e.label = ""
		e.tile = nil
		return
	}
	if width < 96 || height < 40 {
		return
	}
	scale := 2
	if e.tile.Bounds().Dx()*scale > width-16 || e.tile.Bounds().Dy()*scale > height-16 {
		scale = 1
	}
	w, h := e.tile.Bounds().Dx()*scale, e.tile.Bounds().Dy()*scale
	x, y := (width-w)/2, height-h-12
	blendNV12(dst, width, height, image.Rect(x, y, x+w, y+h), func(px, py int) color.NRGBA { return e.tile.NRGBAAt((px-x)/scale, (py-y)/scale) })
}

func blendNV12(dst []byte, width, height int, bounds image.Rectangle, pixel func(int, int) color.NRGBA) {
	r := bounds.Intersect(image.Rect(0, 0, width, height))
	if r.Empty() {
		return
	}
	for y := r.Min.Y &^ 1; y < r.Max.Y; y += 2 {
		for x := r.Min.X &^ 1; x < r.Max.X; x += 2 {
			var alpha, u, v int
			for dy := range 2 {
				for dx := range 2 {
					p := image.Pt(x+dx, y+dy)
					if !p.In(r) {
						continue
					}
					c := pixel(p.X, p.Y)
					a := int(c.A)
					if a == 0 {
						continue
					}
					red, green, blue := int(c.R), int(c.G), int(c.B)
					luma := (16<<16 + 11966*red + 40254*green + 4064*blue + 1<<15) >> 16
					cb := (128<<16 - 6596*red - 22189*green + 28784*blue + 1<<15) >> 16
					cr := (128<<16 + 28784*red - 26145*green - 2639*blue + 1<<15) >> 16
					idx := p.Y*width + p.X
					dst[idx] = byte((int(dst[idx])*(255-a) + luma*a + 127) / 255)
					alpha += a
					u += cb * a
					v += cr * a
				}
			}
			idx := width*height + y/2*width + x
			dst[idx] = byte(min(255, max(0, (int(dst[idx])*(1020-alpha)+u+510)/1020)))
			dst[idx+1] = byte(min(255, max(0, (int(dst[idx+1])*(1020-alpha)+v+510)/1020)))
		}
	}
}
