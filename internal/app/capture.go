package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/desktop"
	"github.com/shiuoei/stools/internal/screen"
	"github.com/shiuoei/stools/internal/settings"
)

// captureController owns OS windows and workers; its fields are main-thread only.
type captureController struct {
	lifecycle         *lifecycleController
	main              *mygo.Window
	ctx               context.Context
	cancel            context.CancelFunc
	workers           sync.WaitGroup
	overlay           *mygo.Window
	pins              map[*mygo.Window]bool
	hotkey            string
	onHotkey          func()
	closed            bool
	restoreRegistered bool
}

func newCaptureController(main *mygo.Window, onHotkey func()) *captureController {
	ctx, cancel := context.WithCancel(context.Background())
	return &captureController{main: main, onHotkey: onHotkey, ctx: ctx, cancel: cancel, pins: make(map[*mygo.Window]bool)}
}

func (b *captureController) actions() *desktop.CaptureActions {
	return &desktop.CaptureActions{QuickSelect: b.quickSelect, Select: b.selectRegion, Import: b.importImage, Output: b.output, SetHotkey: b.setHotkey}
}

func (b *captureController) setHotkey(key string) error {
	if key == b.hotkey {
		return nil
	}
	if key != "" {
		if err := mygo.GlobalShortcut.Register(key, b.onHotkey); err != nil {
			return err
		}
	}
	if b.hotkey != "" {
		mygo.GlobalShortcut.Unregister(b.hotkey)
	}
	b.hotkey = key
	return nil
}

func (b *captureController) close() {
	if b.closed {
		return
	}
	b.closed = true
	b.cancel()
	if b.hotkey != "" {
		mygo.GlobalShortcut.Unregister(b.hotkey)
	}
	if b.restoreRegistered {
		mygo.GlobalShortcut.Unregister("CmdOrCtrl+Shift+X")
	}
	if b.overlay != nil {
		b.overlay.Close()
		b.overlay = nil
	}
	for w := range b.pins {
		w.Close()
	}
	b.pins = nil
}

func (b *captureController) work(parent context.Context, fn func(context.Context)) {
	if b.closed {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(b.ctx, cancel)
	b.workers.Add(1)
	go func() { defer b.workers.Done(); defer cancel(); defer stop(); fn(ctx) }()
}

func (b *captureController) selectRegion(ctx context.Context, delay time.Duration, done func(*capture.Document, error)) {
	b.selectRegionFlow(ctx, delay, nil, done)
}

func (b *captureController) quickSelect(ctx context.Context, delay time.Duration, prefs settings.Preferences, done func(error)) {
	b.selectRegionFlow(ctx, delay, &prefs, func(_ *capture.Document, err error) { done(err) })
}

func (b *captureController) selectRegionFlow(ctx context.Context, delay time.Duration, prefs *settings.Preferences, done func(*capture.Document, error)) {
	if b.closed {
		return
	}
	if b.overlay != nil {
		done(nil, errors.New("已有截图选区正在打开"))
		return
	}
	if b.lifecycle.records.selection != nil || b.lifecycle.records.active {
		done(nil, errors.New("请先完成录屏选区或停止录制"))
		return
	}
	display := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	r := display.Bounds
	target := screen.Target{ID: display.ID, Bounds: image.Rect(r.X, r.Y, r.X+r.Width, r.Y+r.Height)}
	restore := b.lifecycle.hideForWorkflow()
	selectionCtx := ctx
	b.work(ctx, func(ctx context.Context) {
		timer := time.NewTimer(max(delay, 180*time.Millisecond))
		defer timer.Stop()
		var img image.Image
		var err error
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-timer.C:
			img, err = screen.Capture(ctx, target)
		}
		b.main.Update(func() {
			if b.closed {
				return
			}
			if err != nil || selectionCtx.Err() != nil {
				restore()
				if err == nil {
					err = selectionCtx.Err()
				}
				done(nil, err)
				return
			}
			b.openSelection(selectionCtx, img, display, prefs, restore, done)
		})
	})
}

func (b *captureController) openSelection(ctx context.Context, img image.Image, display mygo.Display, prefs *settings.Preferences, restore func(), done func(*capture.Document, error)) {
	bitmap := ui.NewBitmap(img)
	var start, end ui.Point
	dragging, finished, accepting := false, false, false
	var win *mygo.Window
	var quick *desktop.QuickCapture
	finish := func(doc *capture.Document, err error) {
		if finished {
			return
		}
		finished = true
		if quick != nil {
			quick.Close()
			quick = nil
		}
		bitmap = nil
		img = nil
		b.overlay = nil
		if win != nil {
			win.Close()
		}
		if !b.closed {
			restore()
			done(doc, err)
		}
	}
	selected := image.Rect(0, 0, display.Bounds.Width, display.Bounds.Height)
	accepted := func(doc *capture.Document, err error) {
		if finished || b.closed {
			return
		}
		if ctx.Err() != nil {
			finish(nil, ctx.Err())
			return
		}
		if err != nil || prefs == nil || doc == nil {
			finish(doc, err)
			return
		}
		// The full display image belonged only to the selection phase. Release
		// it now; the editor and exports retain exclusively the accepted crop.
		bitmap = nil
		img = nil
		quick = desktop.NewQuickCapture(doc, selected, *prefs, win.Update,
			func(outputCtx context.Context, snap capture.Snapshot, action string, p settings.CapturePreferences, complete func(string, error)) {
				b.outputWithParent(outputCtx, snap, action, p, win, complete)
			}, func() { finish(nil, nil) })
		win.SetTitle("STools · 截图快捷编辑")
		win.Invalidate()
	}
	accept := func(full bool) {
		if finished || accepting {
			return
		}
		bounds := img.Bounds()
		source := img
		if !full {
			w, h := float64(display.Bounds.Width), float64(display.Bounds.Height)
			x0, y0, x1, y1 := float64(min(start.X, end.X))/w, float64(min(start.Y, end.Y))/h, float64(max(start.X, end.X))/w, float64(max(start.Y, end.Y))/h
			r := image.Rect(int(x0*float64(bounds.Dx())), int(y0*float64(bounds.Dy())), int(x1*float64(bounds.Dx())), int(y1*float64(bounds.Dy()))).Intersect(bounds)
			if r.Dx() < 2 || r.Dy() < 2 {
				return
			}
			selected = image.Rect(int(min(start.X, end.X)), int(min(start.Y, end.Y)), int(max(start.X, end.X)), int(max(start.Y, end.Y))).Intersect(selected)
			// Document creation and pixel copies run on a worker.
			accepting = true
			b.work(ctx, func(workerCtx context.Context) {
				doc, err := capture.NewRegion(source, r)
				if workerCtx.Err() != nil {
					err = workerCtx.Err()
				}
				b.main.Update(func() {
					if ctx.Err() != nil {
						finish(nil, ctx.Err())
						return
					}
					accepted(doc, err)
				})
			})
		} else {
			accepting = true
			b.work(ctx, func(workerCtx context.Context) {
				doc, err := capture.New(source)
				if workerCtx.Err() != nil {
					err = workerCtx.Err()
				}
				b.main.Update(func() {
					if ctx.Err() != nil {
						finish(nil, ctx.Err())
						return
					}
					accepted(doc, err)
				})
			})
		}
	}
	win = mygo.NewWindow(mygo.WindowOptions{
		Title: "STools · 选择截图区域", Width: display.Bounds.Width, Height: display.Bounds.Height, UseContentSize: true,
		Transparent: true, BackgroundColor: "rgba(0,0,0,0)",
		Frameless: true, AlwaysOnTop: true, SkipTaskbar: true, DisableResize: true, DisableMinimize: true, DisableMaximize: true,
		Content: ui.View(func(c *ui.Context) {
			c.Root().Background(ui.Transparent)
			if finished {
				return
			}
			if quick != nil {
				quick.View(c)
				return
			}
			ui.Box(c).Fill().Focusable().AutoFocus().Label("截图选区").Draw(func(p *ui.Painter, r ui.Rect) {
				p.Image(bitmap, r, ui.Contain)
				shade := ui.RGBA(0, 0, 0, 0.4)
				x, y, w, h := min(start.X, end.X), min(start.Y, end.Y), max(start.X, end.X)-min(start.X, end.X), max(start.Y, end.Y)-min(start.Y, end.Y)
				if !dragging {
					p.Fill(r, shade, 0)
				} else {
					p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: y}, shade, 0)
					p.Fill(ui.Rect{X: r.X, Y: r.Y + y + h, W: r.W, H: max(0, r.H-y-h)}, shade, 0)
					p.Fill(ui.Rect{X: r.X, Y: r.Y + y, W: x, H: h}, shade, 0)
					p.Fill(ui.Rect{X: r.X + x + w, Y: r.Y + y, W: max(0, r.W-x-w), H: h}, shade, 0)
					p.Stroke(ui.Rect{X: r.X + x, Y: r.Y + y, W: w, H: h}, ui.Hex("#007AFF"), 0, 2)
				}
				p.Fill(ui.Rect{X: r.X + 20, Y: r.Y + 20, W: 420, H: 38}, ui.RGBA(0, 0, 0, 0.8), 8)
				p.Text(r.X+32, r.Y+30, "拖动选择区域 · Enter 截取整屏 · Esc 取消", 14, ui.Hex("#FFFFFF"))
			}).HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerDown:
					if ev.Button != 0 || accepting {
						return false
					}
					start = ui.Point{X: ev.X, Y: ev.Y}
					end = start
					dragging = true
					return true
				case ui.InputPointerMove:
					if !dragging {
						return false
					}
					end = ui.Point{X: ev.X, Y: ev.Y}
					return true
				case ui.InputPointerUp:
					if !dragging {
						return false
					}
					if ev.Canceled {
						dragging = false
						return true
					}
					end = ui.Point{X: ev.X, Y: ev.Y}
					accept(false)
					return true
				}
				return false
			})
			c.OnShortcut(0, ui.KeyEscape, func() { finish(nil, nil) })
			c.OnShortcut(0, ui.KeyEnter, func() { accept(true) })
		}),
	})
	b.overlay = win
	win.SetPosition(display.Bounds.X, display.Bounds.Y)
	win.OnClosed(func() { finish(nil, nil) })
	stop := context.AfterFunc(ctx, func() { b.main.Update(func() { finish(nil, ctx.Err()) }) })
	win.OnClosed(func() { stop() })
	win.Focus()
}

func (b *captureController) importImage(ctx context.Context, source, payload string, done func(*capture.Document, error)) {
	var clipboard []byte
	if source == "clipboard" {
		clipboard = mygo.Clipboard.ReadImage()
	}
	b.work(ctx, func(ctx context.Context) {
		var doc *capture.Document
		var err error
		switch source {
		case "file":
			paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: b.main, Title: "导入图片", Filters: []mygo.FileFilter{{Name: "图片", Extensions: []string{"png", "jpg", "jpeg", "gif", "bmp", "webp"}}}})
			err = e
			if err == nil && len(paths) > 0 && ctx.Err() == nil {
				doc, err = capture.Open(paths[0])
			}
		case "clipboard":
			if len(clipboard) == 0 {
				err = errors.New("剪贴板中没有图片")
			} else {
				doc, err = capture.Decode(clipboard)
			}
		case "base64":
			doc, err = capture.DecodeDataURL(payload)
		default:
			err = errors.New("未知图片来源")
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		b.main.Update(func() {
			if !b.closed {
				done(doc, err)
			}
		})
	})
}

func (b *captureController) output(ctx context.Context, snapshot capture.Snapshot, action string, prefs settings.CapturePreferences, done func(string, error)) {
	b.outputWithParent(ctx, snapshot, action, prefs, b.main, done)
}

func (b *captureController) outputWithParent(ctx context.Context, snapshot capture.Snapshot, action string, prefs settings.CapturePreferences, parent *mygo.Window, done func(string, error)) {
	if action == "pin" && len(b.pins) >= 8 {
		done("", errors.New("最多同时打开 8 张贴图，请先关闭一张"))
		return
	}
	b.work(ctx, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		var result string
		var err error
		var pin image.Image
		switch action {
		case "save", "saveClose":
			var name, path, dir string
			name, err = capture.Filename(prefs.Filename, time.Now())
			if err == nil {
				dir, err = mygo.App.Path(mygo.PathDownloads)
			}
			if err == nil {
				path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, Title: "保存图片", DefaultPath: filepath.Join(dir, name), Filters: []mygo.FileFilter{{Name: "PNG 图片", Extensions: []string{"png"}}, {Name: "JPEG 图片", Extensions: []string{"jpg", "jpeg"}}}})
			}
			if err == nil && path == "" {
				err = errors.New("保存已取消")
			}
			if err == nil && filepath.Ext(path) == "" {
				path += ".png"
			}
			if err == nil {
				err = snapshot.Save(ctx, path)
				result = "图片已保存"
			}
		case "pin":
			pin, err = snapshot.Render(ctx)
			result = "已创建置顶贴图"
		case "copy", "copyClose", "ocr", "upload":
			var data []byte
			data, err = snapshot.PNG(ctx)
			if err == nil {
				switch action {
				case "copy", "copyClose":
					if ctx.Err() == nil {
						err = mygo.Clipboard.WriteImage(data)
						result = "图片已复制"
					}
				case "ocr":
					result, err = capture.OCR(ctx, data, prefs.OCRExecutable, prefs.OCRLanguage)
				case "upload":
					result, err = capture.Upload(ctx, data, prefs.UploadPort, prefs.UploadBed)
				}
			}
		default:
			err = fmt.Errorf("不支持的图片操作")
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		b.main.Update(func() {
			if b.closed {
				return
			}
			if pin != nil && err == nil {
				b.openPin(pin, prefs)
			}
			done(result, err)
		})
	})
}

func (b *captureController) openPin(img image.Image, prefs settings.CapturePreferences) {
	if len(b.pins) >= 8 {
		return
	}
	if !b.restoreRegistered {
		if err := mygo.GlobalShortcut.Register("CmdOrCtrl+Shift+X", func() {
			for w := range b.pins {
				w.SetIgnoreMouseEvents(false)
				b.pins[w] = false
				w.Invalidate()
			}
		}); err == nil {
			b.restoreRegistered = true
		}
	}
	bitmap := ui.NewBitmap(img)
	display := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	scale := min(1.0, min(float64(display.WorkArea.Width-40)/float64(w), float64(display.WorkArea.Height-80)/float64(h)))
	w, h = max(160, int(float64(w)*scale)), max(120, int(float64(h)*scale)+36)
	var win *mygo.Window
	win = mygo.NewWindow(mygo.WindowOptions{Title: "STools · 置顶贴图", Width: w, Height: h, UseContentSize: true, MinWidth: 160, MinHeight: 120, Frameless: true, AlwaysOnTop: true, Content: ui.View(func(c *ui.Context) {
		t := c.Theme()
		ui.Column(c).Fill().Background(t.Background).Border(1, t.Border).Children(func() {
			ui.Row(c).Height(36).Padding(4, 8).Gap(6).DragWindow().Children(func() {
				ui.Text(c, "置顶贴图").FontSize(12).Grow(1)
				ui.Button(c, "穿透").Height(26).Disabled(!b.restoreRegistered).Tooltip("Ctrl / Cmd + Shift + X 恢复鼠标交互").OnClick(func() { b.pins[win] = true; win.SetIgnoreMouseEvents(true) })
				ui.Button(c, "关闭贴图").Height(26).OnClick(func() { win.Close() })
			})
			e := ui.Image(c, bitmap).Grow(1).MinHeight(0).Fit(ui.Contain).DragWindow()
			if prefs.Border {
				e.Border(2, t.Accent)
			}
		})
		c.OnShortcut(0, ui.KeyEscape, func() { win.Close() })
	})})
	b.pins[win] = false
	win.OnClosed(func() { delete(b.pins, win) })
	if prefs.AutoCenter {
		win.SetPosition(display.WorkArea.X+(display.WorkArea.Width-w)/2, display.WorkArea.Y+(display.WorkArea.Height-h)/2)
	} else {
		point := mygo.Screen.CursorScreenPoint()
		win.SetPosition(point.X, point.Y)
	}
}
