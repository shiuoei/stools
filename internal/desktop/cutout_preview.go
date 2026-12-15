package desktop

import (
	"fmt"
	"image"
	"image/color"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/cutout"
)

type cutoutCrop struct {
	rect   image.Rectangle
	bitmap *ui.Bitmap
}

func (s *Shell) cutoutFooter(c *ui.Context, p Palette, busy bool) {
	a := &s.cutout
	disabled := busy || a.mask == nil
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	ui.Button(c, "透明").Selected(a.background == nil).Disabled(disabled).OnClick(func() {
		if a.background != nil {
			s.renderCutout(nil)
		}
	})
	ui.Button(c, "白色").Selected(a.background != nil && *a.background == white).Disabled(disabled).OnClick(func() { s.renderCutout(&white) })
	apply := func() {
		bg, err := cutout.ParseColor(a.hex)
		if err != nil {
			a.status = err.Error()
			return
		}
		s.renderCutout(&bg)
	}
	ui.TextInput(c, &a.hex).Bind(&a.hexHandle).Label("自定义背景色").Placeholder("#RRGGBB").Width(100).Height(32).Disabled(disabled).OnSubmit(apply)
	if bg, err := cutout.ParseColor(a.hex); err == nil {
		ui.Box(c).Width(20).Height(20).Background(ui.RGB(bg.R, bg.G, bg.B)).Radius(5).Border(1, p.Theme.Border)
	} else {
		ui.Box(c).Width(20).Height(20)
	}
	ui.Button(c, "应用颜色").Selected(a.background != nil && *a.background != white).Disabled(disabled).OnClick(apply)
	ui.Spacer(c)
	ui.Button(c, "复制结果").Disabled(busy || a.output == nil).OnClick(func() { s.exportCutout(true, false) })
	ui.Button(c, "另存为 JPEG").Tooltip("白色或自定义背景可保存为 JPEG").Disabled(busy || a.background == nil).OnClick(func() { s.exportCutout(false, true) })
	ui.PrimaryButton(c, "另存为 PNG").Disabled(busy || a.output == nil).OnClick(func() { s.exportCutout(false, false) })
}

func (s *Shell) cutoutPanel(c *ui.Context, p Palette, index int, title, hint string, bitmap *ui.Bitmap, img *image.NRGBA, grid bool) {
	a := &s.cutout
	panel(c.Key(title), p).Basis(0).Grow(1).MinWidth(0).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).Bold().Grow(1)
			if img != nil {
				ui.Text(c, fmt.Sprintf("%d × %d", img.Rect.Dx(), img.Rect.Dy())).FontSize(12).TextColor(p.Theme.TextMuted)
			}
		})
		box := ui.Box(c).Grow(1).MinHeight(0).Radius(8).Background(p.Muted).Label(title + "预览")
		if bitmap == nil {
			box.Center().Children(func() { ui.Text(c, hint).TextColor(p.Theme.TextMuted) })
			return
		}
		bounds := img.Bounds()
		zoom := a.zoom
		if a.picking && index == 0 && a.cancel == nil {
			x, y, over := box.PointerPosition()
			b := box.Bounds()
			fit := imageFit(b.W, b.H, bounds)
			if box.Clicked() && over && x >= fit.X && y >= fit.Y && x < fit.X+fit.W && y < fit.Y+fit.H {
				pt := image.Pt(int((x-fit.X)*float32(bounds.Dx())/fit.W), int((y-fit.Y)*float32(bounds.Dy())/fit.H))
				s.adjustCutout(a.background, &pt, a.tight)
			}
		}
		if zoom > 0 {
			if dx, dy, ok := box.Dragged(); ok {
				a.pan.X -= dx / float32(zoom)
				a.pan.Y -= dy / float32(zoom)
			}
			sz := box.Bounds()
			if sz.W > 0 && sz.H > 0 {
				w, h := min(bounds.Dx(), int(sz.W)/zoom+1), min(bounds.Dy(), int(sz.H)/zoom+1)
				limitX, limitY := float32(bounds.Dx()-w)/2, float32(bounds.Dy()-h)/2
				a.pan.X = min(limitX, max(-limitX, a.pan.X))
				a.pan.Y = min(limitY, max(-limitY, a.pan.Y))
				x, y := int(limitX+a.pan.X), int(limitY+a.pan.Y)
				rect := image.Rect(x, y, x+w, y+h).Add(bounds.Min)
				crop := &a.crops[index]
				if crop.rect != rect {
					*crop = cutoutCrop{rect, ui.NewBitmap(img.SubImage(rect))}
				}
				bitmap = crop.bitmap
				bounds = rect
			}
		}
		box.Draw(func(g *ui.Painter, r ui.Rect) {
			fit := imageFit(r.W, r.H, bounds)
			if zoom > 0 {
				fit.W, fit.H = float32(bounds.Dx()*zoom), float32(bounds.Dy()*zoom)
				fit.X, fit.Y = (r.W-fit.W)/2, (r.H-fit.H)/2
			}
			fit.X += r.X
			fit.Y += r.Y
			g.Clip(r, 8, func() {
				if grid {
					for y := float32(0); y < min(r.H+4, fit.H); y += 16 {
						for x := float32(0); x < min(r.W+4, fit.W); x += 16 {
							if (int(x/16)+int(y/16))%2 == 0 {
								g.Fill(ui.Rect{X: fit.X + x, Y: fit.Y + y, W: min(16, fit.W-x), H: min(16, fit.H-y)}, p.Theme.Border, 0)
							}
						}
					}
				}
				g.Image(bitmap, fit, ui.Contain)
			})
		})
	})
}
