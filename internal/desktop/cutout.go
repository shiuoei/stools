package desktop

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/cutoutpack"
	"github.com/shiuoei/stools/internal/tool/cutout"
)

var ErrCutoutMissing = errors.New("首次使用需安装本地组件，图片不会上传")

type CutoutActions struct {
	Unavailable    string
	Manage         func(context.Context, ComponentAction, cutoutpack.Progress) (cutoutpack.Status, error)
	OpenURL        func(string) error
	Pick           func() (string, error)
	ReadClipboard  func() []byte
	WriteClipboard func([]byte) error
	Infer          func(context.Context, uint64, *image.NRGBA, cutoutpack.Progress) (*image.Gray, error)
	Save           func(context.Context, *image.NRGBA, string, bool) error
}

type cutoutState struct {
	job                        uint64
	cancel                     context.CancelFunc
	status                     string
	original, output           *image.NRGBA
	mask                       *image.Gray
	before, after              *ui.Bitmap
	background                 *color.RGBA
	hex, name                  string
	hexHandle                  ui.Handle
	missing, managing, confirm bool
	component                  cutoutpack.Status
	picking, tight             bool
	subject                    *image.Point
	zoom                       int
	pan                        ui.Point
	crops                      [2]cutoutCrop
}

func (s *Shell) WaitCutout() { s.cutoutWorkers.Wait() }
func (s *Shell) leaveCutout() {
	if s.page != "cutout" {
		return
	}
	if s.cutout.cancel != nil {
		s.cutout.cancel()
	}
	s.cutout = cutoutState{job: s.cutout.job + 1}
}

type cutoutResult struct {
	image, preview *image.NRGBA
	mask           *image.Gray
	png            []byte
	saved          bool
	name, warning  string
	component      cutoutpack.Status
}

// A single operation owns this page until completion. All pointers passed to
// work refer to committed snapshots, never to a mutable view or bitmap.
func (s *Shell) cutoutJob(status string, work func(context.Context, uint64) (cutoutResult, error), done func(*cutoutState, cutoutResult)) {
	a := &s.cutout
	if s.closed || s.page != "cutout" || a.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.job++
	id, dispatch := a.job, s.d.Dispatch
	a.cancel, a.status = cancel, status
	s.cutoutWorkers.Add(1)
	go func() {
		defer s.cutoutWorkers.Done()
		result, err := func() (r cutoutResult, err error) {
			defer func() {
				if recover() != nil {
					err = errors.New("图片处理失败，请换一张图片重试")
				}
			}()
			return work(ctx, id)
		}()
		dispatch(func() {
			defer cancel()
			if s.closed || s.page != "cutout" || s.cutout.job != id {
				return
			}
			a := &s.cutout
			a.cancel = nil
			switch {
			case !result.saved && (ctx.Err() != nil || errors.Is(err, context.Canceled)):
				a.status = "已取消"
			case err != nil:
				if a.managing && result.component != (cutoutpack.Status{}) {
					a.component = result.component
				}
				a.status = err.Error()
				if errors.Is(err, ErrCutoutMissing) {
					a.missing = true
				}
			default:
				done(a, result)
			}
		})
	}()
}

func (s *Shell) importCutout(path string, clipboard bool) {
	if s.cutout.cancel != nil || s.closed || s.page != "cutout" {
		return
	}
	actions := s.d.Cutout
	var data []byte
	if clipboard {
		data = actions.ReadClipboard()
		if len(data) == 0 {
			s.cutout.status = "剪贴板中没有图片"
			return
		}
	}
	s.cutoutJob("正在读取图片…", func(ctx context.Context, _ uint64) (cutoutResult, error) {
		var r cutoutResult
		var err error
		if clipboard {
			r.image, err = cutout.Decode(ctx, bytes.NewReader(data))
		} else {
			if path == "" {
				path, err = actions.Pick()
				if err != nil {
					return r, err
				}
			}
			if ctx.Err() != nil {
				return r, ctx.Err()
			}
			f, e := os.Open(path)
			if e != nil {
				return r, errors.New("无法打开所选图片")
			}
			defer f.Close()
			base := filepath.Base(path)
			r.name = strings.TrimSuffix(base, filepath.Ext(base))
			if len(r.name) > 140 {
				r.name = ""
			}
			r.image, err = cutout.Decode(ctx, f)
		}
		if err == nil {
			r.preview = cutout.Preview(r.image)
		}
		return r, err
	}, func(a *cutoutState, r cutoutResult) {
		*a = cutoutState{job: a.job, name: r.name, hex: "#3978D4", original: r.image, before: ui.NewBitmap(r.preview), status: "图片已载入，点击「去背景」开始处理"}
	})
}

func (s *Shell) renderCutout(bg *color.RGBA) {
	s.adjustCutout(bg, s.cutout.subject, s.cutout.tight)
}

func (s *Shell) adjustCutout(bg *color.RGBA, point *image.Point, tight bool) {
	progress := s.cutoutProgress()
	src, mask, infer := s.cutout.original, s.cutout.mask, s.d.Cutout.Infer
	if src == nil {
		return
	}
	status := "正在合成背景…"
	if mask == nil {
		status = "正在本机识别主体…"
	}
	s.cutoutJob(status, func(ctx context.Context, id uint64) (cutoutResult, error) {
		var err error
		if mask == nil {
			mask, err = infer(ctx, id, src, progress)
			if err != nil {
				return cutoutResult{}, err
			}
		}
		adjusted, err := cutout.Adjust(ctx, mask, point, tight)
		if err != nil {
			return cutoutResult{}, err
		}
		img, err := cutout.Composite(ctx, src, adjusted, bg)
		if err != nil {
			return cutoutResult{}, err
		}
		r := cutoutResult{image: img, preview: cutout.Preview(img), mask: mask}
		var sum int64
		for _, v := range adjusted.Pix {
			sum += int64(v)
		}
		if sum < int64(len(mask.Pix))*2 || sum > int64(len(mask.Pix))*253 {
			r.warning = "主体几乎为空或覆盖整幅图片，请检查抠图效果"
		}
		return r, nil
	}, func(a *cutoutState, r cutoutResult) {
		a.crops[1] = cutoutCrop{}
		a.subject, a.tight, a.picking = point, tight, false
		a.background, a.mask, a.output, a.after = bg, r.mask, r.image, ui.NewBitmap(r.preview)
		a.status = "处理完成，请检查边缘后保存"
		if r.warning != "" {
			a.status += " · " + r.warning
		}
	})
}

func (s *Shell) exportCutout(clipboard, jpg bool) {
	img, actions := s.cutout.output, s.d.Cutout
	if img == nil || (jpg && s.cutout.background == nil) {
		return
	}
	name := "去背景"
	if s.cutout.name != "" {
		name = s.cutout.name + "-去背景"
	}
	s.cutoutJob("正在导出图片…", func(ctx context.Context, _ uint64) (cutoutResult, error) {
		if !clipboard {
			err := actions.Save(ctx, img, name, jpg)
			return cutoutResult{saved: err == nil}, err
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			return cutoutResult{}, errors.New("PNG 编码失败")
		}
		return cutoutResult{png: b.Bytes()}, ctx.Err()
	}, func(a *cutoutState, r cutoutResult) {
		a.status = "PNG 已保存"
		if jpg {
			a.status = "JPEG 已保存"
		}
		if clipboard {
			a.status = "已复制到剪贴板"
			if actions.WriteClipboard(r.png) != nil {
				a.status = "无法写入剪贴板，请稍后重试"
			}
		}
	})
}

func (s *Shell) cutoutPage(c *ui.Context, p Palette) {
	if reason := s.d.Cutout.Unavailable; reason != "" {
		ui.Column(c).Fill().Gap(16).Children(func() {
			header(c, "图片去背景", reason)
			ui.Button(c, "返回工具中心").OnClick(func() { s.showCollection(s.collection) })
		})
		return
	}
	a := &s.cutout
	busy := a.cancel != nil
	cancel := func() {
		if a.cancel != nil {
			a.cancel()
			a.status = "正在取消…"
		}
	}
	start := func() {
		if a.mask == nil && !a.managing && !a.missing {
			s.renderCutout(nil)
		}
	}
	ui.Column(c).Fill().Gap(16).Children(func() {
		ui.Row(c).Gap(12).Children(func() {
			header(c, "图片去背景", "图片仅在本机处理，保留原图尺寸")
			ui.Spacer(c)
			if a.managing {
				ui.Button(c, "返回图片").Disabled(busy).OnClick(s.closeComponents)
			} else {
				ui.Button(c, "组件管理").Disabled(busy).OnClick(func() { a.managing = true; s.manageCutout(InspectComponent) })
			}
			ui.Button(c, "返回工具中心").OnClick(func() { s.showCollection(s.collection) })
		})
		if a.managing {
			s.cutoutManager(c, p, cancel)
			return
		}
		ui.Row(c).Gap(8).Children(func() {
			ui.Button(c, "选择图片").Disabled(busy).OnClick(func() { s.importCutout("", false) })
			ui.Button(c, "粘贴图片").Tooltip("Ctrl + V").Disabled(busy).OnClick(func() { s.importCutout("", true) })
			ui.Button(c, "清空").Disabled(busy || a.original == nil).OnClick(s.leaveCutout)
			ui.Spacer(c)
			if a.original != nil && !a.missing && !busy {
				if a.mask != nil {
					ui.Button(c, "选择主体").Selected(a.picking).Tooltip("点击原图中已识别的独立主体").OnClick(func() {
						a.picking = !a.picking
						a.status = ""
						if a.picking {
							a.zoom = 0
							a.pan = ui.Point{}
							a.status = "点击左侧原图中的主体，仅保留该区域。相连的主体会一起保留"
						}
					})
					if a.subject != nil {
						ui.Button(c, "全部主体").OnClick(func() { s.adjustCutout(a.background, nil, a.tight) })
					}
					ui.Button(c, "收紧边缘").Selected(a.tight).Tooltip("减弱边缘的低透明度像素，再次点击恢复").OnClick(func() { s.adjustCutout(a.background, a.subject, !a.tight) })
				}
				for i, label := range []string{"适应", "100%", "200%"} {
					ui.Button(c.Key(label), label).Selected(a.zoom == i).Tooltip("原图和结果联动缩放，放大后拖动查看细节").OnClick(func() {
						if a.picking {
							a.status = ""
							a.picking = false
						}
						a.zoom = i
						if i == 0 {
							a.pan = ui.Point{}
							a.crops = [2]cutoutCrop{}
						}
					})
				}
			}
			if busy {
				ui.Button(c, "取消").OnClick(cancel)
			} else if a.missing {
				ui.Button(c, "稍后").OnClick(func() { a.missing = false; a.status = "可在组件管理中安装" })
				ui.Button(c, "导入离线包").OnClick(func() { s.manageCutout(ImportComponent) })
				ui.PrimaryButton(c, "下载并去背景（约 83 MB）").OnClick(func() { s.manageCutout(DownloadComponent) })
			} else if a.mask == nil {
				ui.PrimaryButton(c, "去背景").Tooltip("Ctrl + Enter").Disabled(a.original == nil).OnClick(start)
			}
		})
		zone := ui.Row(c).Grow(1).MinHeight(0).Gap(16).AlignItems(ui.Stretch).Children(func() {
			s.cutoutPanel(c, p, 0, "原图", "拖入一张图片", a.before, a.original, false)
			s.cutoutPanel(c, p, 1, "处理结果", "去背景后在这里预览", a.after, a.output, a.background == nil)
		})
		if paths := zone.DroppedFiles(); len(paths) > 0 && !busy {
			if len(paths) != 1 {
				a.status = "一次只能处理一张图片"
			} else {
				s.importCutout(paths[0], false)
			}
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			s.cutoutFooter(c, p, busy)
		})
		status := a.status
		if status == "" {
			status = "支持 PNG、JPEG、BMP 和静态 WebP，最大 32 MiB、2400 万像素"
		}
		ui.Text(c, status).Role(ui.RoleStatus).FontSize(12).SingleLine().TextColor(p.Theme.TextMuted)
	})
	if !a.managing && !a.hexHandle.Focused(c) {
		c.OnShortcut(ui.Cmd, ui.KeyV, func() { s.importCutout("", true) })
	}
	c.OnShortcut(ui.Cmd, ui.KeyEnter, start)
	c.OnShortcut(0, ui.KeyEscape, func() {
		if busy {
			cancel()
		} else if a.managing {
			s.closeComponents()
		} else if a.picking {
			a.picking = false
			a.status = ""
		}
	})
}
