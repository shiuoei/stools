package desktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/cutoutpack"
	"github.com/shiuoei/stools/internal/tool"
)

func cutoutFrame(t *testing.T, tt *ui.Tester, q chan func()) {
	t.Helper()
	select {
	case f := <-q:
		f()
		tt.Frame()
	case <-time.After(5 * time.Second):
		t.Fatal("missing cutout result")
	}
}

func TestCutoutWorkflow(t *testing.T) {
	s, q := fixture(t)
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 128})
	var b bytes.Buffer
	if err := png.Encode(&b, src); err != nil {
		t.Fatal(err)
	}
	calls := 0
	var result []byte
	s.d.Cutout = &CutoutActions{
		ReadClipboard:  func() []byte { return b.Bytes() },
		WriteClipboard: func(data []byte) error { result = data; return nil },
		Infer: func(ctx context.Context, id uint64, img *image.NRGBA, _ cutoutpack.Progress) (*image.Gray, error) {
			calls++
			mask := image.NewGray(img.Rect)
			mask.Pix[0] = 128
			return mask, nil
		},
	}
	s.d.Catalog = append(s.d.Catalog, tool.CutoutEntry())
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "图像与屏幕")
	click(t, tt, "启动 图片去背景")
	click(t, tt, "粘贴图片")
	cutoutFrame(t, tt, q)
	click(t, tt, "去背景")
	cutoutFrame(t, tt, q)
	if s.cutout.output.NRGBAAt(0, 0).A != 64 {
		t.Fatal("lost alpha")
	}
	click(t, tt, "白色")
	cutoutFrame(t, tt, q)
	if s.cutout.output.NRGBAAt(1, 1).A != 255 || calls != 1 {
		t.Fatal("background reran model")
	}
	click(t, tt, "100%")
	click(t, tt, "200%")
	if s.cutout.zoom != 2 || s.cutout.crops[0].bitmap == nil || s.cutout.crops[1].bitmap == nil {
		t.Fatal("linked preview not available")
	}
	click(t, tt, "适应")
	s.cutout.hex = "#123456"
	click(t, tt, "应用颜色")
	cutoutFrame(t, tt, q)
	if s.cutout.output.NRGBAAt(1, 1) != (color.NRGBA{R: 18, G: 52, B: 86, A: 255}) || calls != 1 {
		t.Fatal("wrong custom background")
	}
	click(t, tt, "透明")
	cutoutFrame(t, tt, q)
	click(t, tt, "复制结果")
	cutoutFrame(t, tt, q)
	img, err := png.Decode(bytes.NewReader(result))
	if err != nil || color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA).A != 64 {
		t.Fatal("wrong clipboard PNG")
	}
	click(t, tt, "清空")
	if s.cutout.output != nil || s.cutout.original != nil {
		t.Fatal("not cleared")
	}
	click(t, tt, "粘贴图片")
	click(t, tt, "返回工具中心")
	cutoutFrame(t, tt, q)
	if s.page != "tools" || s.cutout.original != nil {
		t.Fatal("stale result after leaving page")
	}
}

func TestCutoutInstallRequiresExplicitChoice(t *testing.T) {
	s, q := fixture(t)
	s.page = "cutout"
	img := image.NewNRGBA(image.Rect(0, 0, 3, 3))
	s.cutout.original = img
	installed := false
	s.d.Cutout = &CutoutActions{
		Infer: func(ctx context.Context, id uint64, src *image.NRGBA, _ cutoutpack.Progress) (*image.Gray, error) {
			if !installed {
				return nil, ErrCutoutMissing
			}
			return image.NewGray(src.Rect), nil
		},
		Manage: func(ctx context.Context, op ComponentAction, _ cutoutpack.Progress) (cutoutpack.Status, error) {
			if op != ImportComponent {
				t.Error("unexpected network request")
			}
			installed = true
			return cutoutpack.Status{Ready: true}, nil
		},
	}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "去背景")
	cutoutFrame(t, tt, q)
	if installed || !s.cutout.missing || s.cutout.original != img {
		t.Fatal("missing component state")
	}
	click(t, tt, "导入离线包")
	cutoutFrame(t, tt, q)
	cutoutFrame(t, tt, q)
	if !installed || s.cutout.output == nil || s.cutout.missing {
		t.Fatal("no automatic retry after installation")
	}
}

func TestPreviewCutout(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, size := range []image.Point{{X: 1100, Y: 680}, {X: 1280, Y: 760}} {
			s, _ := fixture(t)
			s.d.Catalog = append(s.d.Catalog, tool.CutoutEntry())
			s.page = "cutout"
			s.prefs.Theme = theme
			s.d.Cutout = &CutoutActions{}
			{
				src := image.NewNRGBA(image.Rect(0, 0, 480, 360))
				out := image.NewNRGBA(src.Rect)
				for y := range 360 {
					for x := range 480 {
						v := color.NRGBA{R: 215, G: 226, B: 236, A: 255}
						if (x-240)*(x-240)+(y-180)*(y-180) < 125*125 {
							v = color.NRGBA{R: 240, G: uint8(90 + x/4), B: 42, A: 255}
							out.SetNRGBA(x, y, v)
						}
						src.SetNRGBA(x, y, v)
					}
				}
				s.cutout = cutoutState{hex: "#3978D4", original: src, output: out, mask: image.NewGray(src.Rect), before: ui.NewBitmap(src), after: ui.NewBitmap(out), status: "处理完成，请检查边缘后保存"}
			}
			for _, mode := range []string{"", "-components", "-selection", "-missing", "-empty"} {
				if mode == "-selection" {
					s.cutout.subject = &image.Point{X: 240, Y: 180}
				}
				if mode == "-missing" {
					s.cutout = cutoutState{original: s.cutout.original, before: s.cutout.before, hex: "#3978D4"}
				}
				if mode == "-empty" {
					s.cutout = cutoutState{}
				}
				s.cutout.managing = mode == "-components"
				s.cutout.missing = mode == "-missing"
				if s.cutout.managing {
					s.cutout.component = cutoutpack.Status{Copies: 2, Ready: true, Backup: true, Bundled: true, Bytes: 37521754}
				}
				if s.cutout.missing {
					s.cutout.status = ErrCutoutMissing.Error()
				}
				tt := ui.NewTester(s.View, size.X, size.Y)
				for _, a := range tt.AccessAll() {
					if a.Role == ui.RoleButton {
						b := a.Bounds
						if b.X < 0 || b.Y < 0 || b.X+b.W > float32(size.X)+1 || b.Y+b.H > float32(size.Y)+1 {
							t.Fatal("control outside viewport", a.Name)
						}
					}
				}
				if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" {
					f, err := os.Create(filepath.Join(dir, fmt.Sprintf("cutout-%s-%d%s.png", theme, size.X, mode)))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(f, tt.Image())
					if e := f.Close(); err != nil || e != nil {
						t.Fatal("preview failed")
					}
				}
			}
		}
	}
}

func TestCutoutPickAndRestore(t *testing.T) {
	s, q := fixture(t)
	s.page = "cutout"
	s.d.Cutout = &CutoutActions{}
	src := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	mask := image.NewGray(src.Rect)
	for i := range mask.Pix {
		src.Pix[i*4+3] = 255
		if i%100 < 45 || i%100 > 55 {
			mask.Pix[i] = 255
		}
	}
	s.cutout = cutoutState{original: src, mask: mask, before: ui.NewBitmap(src), output: src, after: ui.NewBitmap(src)}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "选择主体")
	rect, ok := tt.Find("原图预览")
	if !ok {
		t.Fatal("missing accessible preview")
	}
	tt.ClickAt(rect.X+rect.W*0.3, rect.Y+rect.H/2)
	cutoutFrame(t, tt, q)
	if s.cutout.subject == nil || s.cutout.output.NRGBAAt(75, 50).A != 0 || s.cutout.output.NRGBAAt(25, 50).A != 255 {
		t.Fatal("wrong subject", s.cutout.status)
	}
	click(t, tt, "全部主体")
	cutoutFrame(t, tt, q)
	if s.cutout.subject != nil || s.cutout.output.NRGBAAt(75, 50).A != 255 {
		t.Fatal("restore failed")
	}
}

func TestCutoutPreinstall(t *testing.T) {
	s, q := fixture(t)
	s.page = "cutout"
	var calls []ComponentAction
	s.d.Cutout = &CutoutActions{Manage: func(ctx context.Context, op ComponentAction, p cutoutpack.Progress) (cutoutpack.Status, error) {
		calls = append(calls, op)
		return cutoutpack.Status{Ready: op == DownloadComponent}, nil
	}}
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "组件管理")
	cutoutFrame(t, tt, q)
	click(t, tt, "下载组件（约 83 MB）")
	cutoutFrame(t, tt, q)
	if len(calls) != 2 || calls[0] != InspectComponent || calls[1] != DownloadComponent || !s.cutout.component.Ready || s.cutout.cancel != nil {
		t.Fatal("preinstall did not finish")
	}
	click(t, tt, "返回图片")
	if s.cutout.managing || s.cutout.original != nil {
		t.Fatal("unexpected image")
	}
}
