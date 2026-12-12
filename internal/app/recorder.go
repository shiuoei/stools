package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/desktop"
	"github.com/shiuoei/stools/internal/fileops"
	"github.com/shiuoei/stools/internal/screen/recording"
	"github.com/shiuoei/stools/internal/screen/recording/winrec"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

type recorderController struct {
	lifecycle                          *lifecycleController
	restore                            func()
	main, controls, selection          *mygo.Window
	workers                            sync.WaitGroup
	closed, active, shortcut, quitting bool
	stop                               func()
	togglePause                        func()
	pauseShortcut                      bool
	event                              recorder.Event
	tempMu                             sync.Mutex
	temporary                          *fileops.Recording
	needsAttention                     func() bool
	isRunning                          func() bool
	requestSave, requestStop           func()
}

func (b *recorderController) close() {
	if b.closed {
		return
	}
	b.closed = true
	if b.stop != nil {
		b.stop()
	}
	if b.selection != nil {
		b.selection.Close()
	}
	b.end()
}
func (b *recorderController) end() {
	b.active = false
	if b.shortcut {
		mygo.GlobalShortcut.Unregister("Ctrl+Shift+F10")
		b.shortcut = false
	}
	if b.pauseShortcut {
		mygo.GlobalShortcut.Unregister("Ctrl+Shift+F9")
		b.pauseShortcut = false
	}
	if b.controls != nil {
		w := b.controls
		b.controls = nil
		w.Close()
	}
	b.stop = nil
	if !b.closed {
		b.main.SetContentProtection(false)
		if b.restore != nil {
			b.restore()
			b.restore = nil
		}
		if b.lifecycle != nil && b.lifecycle.tray != nil {
			b.lifecycle.tray.refresh()
		}
		b.maybeQuit()
	}
}
func (b *recorderController) requestQuit(resume bool) {
	b.quitting = resume
	b.lifecycle.showMain()
	if b.isRunning != nil && b.isRunning() {
		if b.requestStop != nil {
			b.requestStop()
		}
	} else if b.requestSave != nil {
		b.requestSave()
	}
}
func (b *recorderController) maybeQuit() {
	if b.quitting && !b.closed && !b.active && (b.needsAttention == nil || !b.needsAttention()) {
		b.quitting = false
		mygo.App.Quit()
	}
}

func (b *recorderController) cancelQuit() {
	b.quitting = false
	if b.lifecycle != nil {
		b.lifecycle.cancelPendingQuit()
	}
}
func (b *recorderController) releaseTemporary() {
	b.tempMu.Lock()
	r := b.temporary
	b.temporary = nil
	b.tempMu.Unlock()
	if r != nil {
		r.Close()
	}
}

func (b *recorderController) begin(dark bool, stop func()) error {
	if b.closed || b.active || b.selection != nil {
		return errors.New("另一个录制或选区任务正在运行")
	}
	b.active = true
	b.stop = stop
	b.event = recorder.Event{State: "prepared"}
	b.shortcut = mygo.GlobalShortcut.Register("Ctrl+Shift+F10", stop) == nil
	b.pauseShortcut = mygo.GlobalShortcut.Register("Ctrl+Shift+F9", func() {
		if b.togglePause != nil {
			b.togglePause()
		}
	}) == nil
	w := mygo.NewWindow(mygo.WindowOptions{Title: "STools · 正在录制", Width: 360, Height: 180, UseContentSize: true, Hidden: true, AlwaysOnTop: true, SkipTaskbar: true, DisableResize: true, Content: ui.View(func(c *ui.Context) {
		c.SetTheme(desktop.RecorderTheme(dark))
		ui.Column(c).Fill().Padding(16).Gap(10).Children(func() {
			status := "准备录制"
			switch b.event.State {
			case "countdown":
				status = fmt.Sprintf("%d 秒后开始录制", b.event.Countdown)
			case "started", "recording":
				status = "正在录制"
			case "pausing":
				status = "正在暂停"
			case "paused":
				status = "已暂停"
			case "resuming":
				status = "正在继续"
			case "resumed":
				status = "正在录制"
			case "finalizing":
				status = "正在完成视频"
			}
			ui.Text(c, status).Bold().Role(ui.RoleStatus)
			n := int(b.event.Elapsed / time.Second)
			ui.Textf(c, "%02d:%02d:%02d", n/3600, n/60%60, n%60).FontSize(22)
			ui.Row(c).Gap(8).Children(func() {
				label := "暂停"
				if b.event.State == "paused" {
					label = "继续"
				}
				ui.Button(c, label).Disabled(b.event.State != "started" && b.event.State != "recording" && b.event.State != "resumed" && b.event.State != "paused").OnClick(func() {
					if b.togglePause != nil {
						b.togglePause()
					}
				})
				ui.PrimaryButton(c, "停止并保存").Disabled(b.event.State == "finalizing").OnClick(stop)
				ui.Button(c, "返回主窗口").OnClick(b.lifecycle.showMain)
			})
			if !b.shortcut {
				ui.Text(c, "全局停止键被占用，请使用停止按钮").FontSize(10)
			}
		})
	})})
	b.controls = w
	w.SetContentProtection(true)
	w.OnClose(func(e *mygo.CloseEvent) {
		if b.active {
			e.PreventDefault()
			stop()
			b.lifecycle.showMain()
		}
	})
	// The control strip is a native window but must not steal focus from the
	// recorded application. Reuse the tested platform adapter.
	if err := customsNoActivate(w.NativeHandle()); err != nil {
		b.end()
		return err
	}
	b.main.SetContentProtection(true)
	b.restore = b.lifecycle.hideForWorkflow()
	w.ShowInactive()
	if b.lifecycle.tray != nil {
		b.lifecycle.tray.refresh()
	}
	return nil
}

func (b *recorderController) actions() *desktop.RecorderActions {
	return &desktop.RecorderActions{Supported: winrec.Supported(), Sources: winrec.Sources,
		AudioDevices: winrec.AudioDevices,
		Recover:      b.recoverRecording,
		TestAudio: func(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
			path, err := recorderExecutable()
			if err != nil {
				return err
			}
			return (recording.Engine{Executable: path}).TestAudio(ctx, c, emit)
		},
		Prepare: func(ctx context.Context, done func(string, error)) {
			if b.closed {
				return
			}
			b.workers.Add(1)
			go func() {
				defer b.workers.Done()
				b.tempMu.Lock()
				old := b.temporary
				b.temporary = nil
				b.tempMu.Unlock()
				if old != nil {
					old.Discard()
				}
				r, err := fileops.NewRecording()
				var path string
				if err == nil && ctx.Err() != nil {
					r.Discard()
					err = ctx.Err()
				}
				if err == nil {
					path = r.Path()
					b.tempMu.Lock()
					b.temporary = r
					b.tempMu.Unlock()
				}
				b.main.Update(func() {
					if !b.closed {
						done(path, err)
					}
				})
			}()
		},
		Save: func(ctx context.Context, source string, incomplete bool, progress func(int64, int64), done func(string, error)) {
			if b.closed {
				return
			}
			b.lifecycle.showMain()
			b.tempMu.Lock()
			r := b.temporary
			b.tempMu.Unlock()
			if r == nil {
				done("", errors.New("本次录像已不可用"))
				return
			}
			b.workers.Add(1)
			go func() {
				defer b.workers.Done()
				dir, _ := mygo.App.Path(mygo.PathVideos)
				title, extension := "保存录制的视频", ".mp4"
				if incomplete {
					title = "保留未完成录像（可能无法播放）"
					extension = ".partial.mp4"
				}
				path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: b.main, Title: title, DefaultPath: filepath.Join(dir, "STools_"+time.Now().Format("20060102_150405.000")+extension), Filters: []mygo.FileFilter{{Name: "MP4 视频", Extensions: []string{"mp4"}}}})
				if path != "" && filepath.Ext(path) == "" {
					path += ".mp4"
				}
				if err == nil && path != "" {
					err = r.ExportWithProgress(ctx, source, path, func(copied, total int64) {
						b.main.Update(func() {
							if !b.closed && ctx.Err() == nil && progress != nil {
								progress(copied, total)
							}
						})
					})
					if err == nil {
						r.Discard()
					}
				}
				b.main.Update(func() {
					if b.closed {
						return
					}
					if err == nil && path != "" {
						b.tempMu.Lock()
						if b.temporary == r {
							b.temporary = nil
						}
						b.tempMu.Unlock()
					} else {
						b.cancelQuit()
					}
					done(path, err)
					b.maybeQuit()
				})
			}()
		},
		Discard: func(done func()) {
			if b.closed {
				return
			}
			b.tempMu.Lock()
			r := b.temporary
			b.tempMu.Unlock()
			b.workers.Add(1)
			go func() {
				defer b.workers.Done()
				if r != nil {
					r.Discard()
				}
				b.main.Update(func() {
					if b.closed {
						return
					}
					b.tempMu.Lock()
					if b.temporary == r {
						b.temporary = nil
					}
					b.tempMu.Unlock()
					done()
					b.maybeQuit()
				})
			}()
		},
		Select: b.selectRegion, Begin: b.begin, End: b.end,
		Update: func(e recorder.Event) {
			previous := b.event.State
			b.event = e
			if previous != e.State && b.lifecycle.tray != nil {
				b.lifecycle.tray.refresh()
			}
			if b.controls != nil {
				b.controls.Invalidate()
			}
		},
		RunControlled: func(ctx context.Context, c recorder.Config, requests <-chan bool, emit func(recorder.Event)) error {
			path, err := recorderExecutable()
			if err != nil {
				return err
			}
			b.tempMu.Lock()
			r := b.temporary
			b.tempMu.Unlock()
			if r == nil || r.Path() != c.Output {
				return errors.New("录制会话已变化")
			}
			defer r.Seal()
			return (recording.Engine{Executable: path}).RunControlled(ctx, c, requests, func(e recorder.Event) {
				if e.Path != "" {
					r.Track(e.Path)
				}
				emit(e)
			})
		}, Reveal: func(path string) error { mygo.Shell.ShowItemInFolder(path); return nil },
	}
}

func recorderExecutable() (string, error) {
	dir, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return "", errors.New("无法定位录制引擎")
	}
	path := filepath.Join(dir, "bin", "stools-recorder.exe")
	if !mygo.App.IsPackaged() {
		dev := filepath.Join(dir, "windows-amd64", "bin", "stools-recorder.exe")
		if _, err := os.Stat(dev); err == nil {
			path = dev
		}
	}
	return path, nil
}

func (b *recorderController) selectRegion(ctx context.Context, source recorder.Source, dark bool, done func(image.Rectangle, error)) {
	if b.closed || b.selection != nil || b.active {
		done(image.Rectangle{}, errors.New("已有选区或录制任务"))
		return
	}
	var display *mygo.Display
	for _, d := range mygo.Screen.Displays() {
		if uint64(d.ID) == source.Handle {
			copy := d
			display = &copy
			break
		}
	}
	if display == nil {
		done(image.Rectangle{}, errors.New("显示器已变化，请刷新录制源"))
		return
	}
	d := *display
	restore := b.lifecycle.hideForWorkflow()
	finished := false
	var w *mygo.Window
	finish := func(r image.Rectangle, err error) {
		if finished {
			return
		}
		finished = true
		b.selection = nil
		if w != nil {
			w.Close()
		}
		if !b.closed {
			restore()
			done(r, err)
		}
	}
	editor := desktop.NewRecordingRegionEditor(source, d.Bounds.Width, d.Bounds.Height, dark, func(r image.Rectangle) { finish(r, nil) })
	w = mygo.NewWindow(mygo.WindowOptions{Title: "STools · 选择录制区域", Width: d.Bounds.Width, Height: d.Bounds.Height, UseContentSize: true, Transparent: true, Frameless: true, AlwaysOnTop: true, SkipTaskbar: true, DisableResize: true, DisableMinimize: true, DisableMaximize: true, BackgroundColor: "rgba(0,0,0,0)", Content: ui.View(editor.View)})
	b.selection = w
	w.SetPosition(d.Bounds.X, d.Bounds.Y)
	w.SetContentProtection(true)
	w.OnClosed(func() { finish(image.Rectangle{}, nil) })
	stop := context.AfterFunc(ctx, func() { b.main.Update(func() { finish(image.Rectangle{}, ctx.Err()) }) })
	w.OnClosed(func() { stop() })
	w.Focus()
}

func recordingRegion(start, end ui.Point, width, height int, source recorder.Source) (image.Rectangle, error) {
	return recorder.RegionFromPoints(float64(start.X), float64(start.Y), float64(end.X), float64(end.Y), width, height, source)
}
