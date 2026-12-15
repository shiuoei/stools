package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

type RecorderActions struct {
	Supported     bool
	Sources       func(context.Context, bool) ([]recorder.Source, error)
	AudioDevices  func(context.Context) ([]recorder.AudioDevice, error)
	TestAudio     func(context.Context, recorder.Config, func(recorder.Event)) error
	Recover       func(context.Context, func(recorder.Event), func(recorder.Event, error))
	Prepare       func(context.Context, func(string, error))
	Save          func(context.Context, string, bool, func(int64, int64), func(string, error))
	Discard       func(func())
	Select        func(context.Context, recorder.Source, bool, func(image.Rectangle, error))
	Run           func(context.Context, recorder.Config, func(recorder.Event)) error
	RunControlled func(context.Context, recorder.Config, <-chan bool, func(recorder.Event)) error
	Begin         func(bool, func()) error
	Update        func(recorder.Event)
	End           func()
	Reveal        func(string) error
}

type recorderState struct {
	mode, selected, countdown                            int
	frameRate, quality                                   int
	qualityOpen                                          bool
	fragmented, recovering                               bool
	systemVolume, micVolume                              float64
	saveJob                                              uint64
	saveCopied, saveTotal                                int64
	saveCopying, saveStopping                            bool
	cursor, system, mic                                  bool
	effectsOpen, clicks, keys                            bool
	sources                                              []recorder.Source
	crop                                                 image.Rectangle
	status                                               string
	loading, running, stopping                           bool
	pending, saving, discarding, confirmDiscard          bool
	job, listJob                                         uint64
	cancel                                               context.CancelFunc
	pauseRequests                                        chan bool
	paused, pausePending                                 bool
	pauseTarget                                          bool
	event                                                recorder.Event
	player                                               *ui.VideoPlayer
	audioOpen, audioLoading, audioTesting, audioStopping bool
	audioDevices                                         []recorder.AudioDevice
	systemID, micID, audioStatus                         string
	audioListJob, audioTestJob                           uint64
	audioCancel                                          context.CancelFunc
	systemLevel, micLevel                                float64
}

func newRecorderState() recorderState {
	return recorderState{cursor: true, selected: -1, countdown: 1, quality: 1, fragmented: true, systemVolume: 100, micVolume: 100, status: "选择录制源，开始录制；停止后选择保存位置"}
}

func (s *Shell) refreshRecordingSources() {
	a := &s.recording
	if s.closed || a.running || a.loading || s.d.Recorder == nil || s.d.Recorder.Sources == nil {
		return
	}
	a.loading = true
	a.listJob++
	id := a.listJob
	windowsOnly := a.mode == 1
	s.recordWorkers.Add(1)
	go func() {
		defer s.recordWorkers.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rows, err := s.d.Recorder.Sources(ctx, windowsOnly)
		s.d.Dispatch(func() {
			if s.closed || a.listJob != id {
				return
			}
			a.loading = false
			if err != nil {
				a.status = err.Error()
				return
			}
			a.sources = rows
			a.selected = -1
			a.crop = image.Rectangle{}
			if len(rows) > 0 {
				a.selected = 0
				a.status = "录制源已更新"
			} else {
				a.status = "未检测到可录制目标，请确认窗口未最小化"
			}
		})
	}()
}

func (s *Shell) startRecording() {
	a := &s.recording
	actions := s.d.Recorder
	if s.closed || a.running || a.loading || a.audioTesting || actions == nil || !actions.Supported || (actions.Run == nil && actions.RunControlled == nil) || actions.Prepare == nil {
		return
	}
	if a.selected < 0 || a.selected >= len(a.sources) {
		a.status = "请先选择录制源"
		return
	}
	if a.mode == 2 && a.crop.Empty() {
		a.status = "请先框选录制区域"
		return
	}
	if a.pending || a.saving || a.discarding {
		a.status = "请先保存或放弃本次录像"
		return
	}
	if a.player != nil {
		a.player.Close()
		a.player = nil
	}
	c := a.audioConfig()
	c.Source, c.Crop = a.sources[a.selected], a.crop
	c.FPS, c.Quality = []int{30, 60}[a.frameRate], []string{"compact", "balanced", "high"}[a.quality]
	c.Fragmented = a.fragmented
	c.Cursor, c.ClickEffects, c.KeyEffects = a.cursor, a.clicks, a.keys
	c.Countdown = []int{0, 3, 5}[a.countdown]
	a.running = true
	a.paused, a.pausePending = false, false
	a.pauseRequests = make(chan bool, 1)
	requests := a.pauseRequests
	a.stopping = false
	a.job++
	id := a.job
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.status = "正在准备录制…"
	a.event = recorder.Event{}
	actions.Prepare(ctx, func(path string, err error) {
		if s.closed || a.job != id {
			cancel()
			return
		}
		if err != nil || path == "" || ctx.Err() != nil {
			a.running = false
			cancel()
			a.cancel = nil
			a.status = "已取消录制"
			if err != nil {
				a.status = err.Error()
			}
			if actions.End != nil {
				actions.End()
			}
			return
		}
		c.Output = path
		if err = c.Validate(); err != nil {
			a.running = false
			cancel()
			a.cancel = nil
			a.status = err.Error()
			if actions.End != nil {
				actions.End()
			}
			return
		}
		if actions.Begin != nil {
			if err = actions.Begin(s.dark, s.stopRecording); err != nil {
				a.running = false
				cancel()
				a.cancel = nil
				a.status = err.Error()
				return
			}
		}
		a.status = "正在准备录制设备…"
		s.recordWorkers.Add(1)
		go func() {
			defer s.recordWorkers.Done()
			defer cancel()
			var mu sync.Mutex
			var latest recorder.Event
			pending := false
			run := actions.Run
			if actions.RunControlled != nil {
				run = func(ctx context.Context, c recorder.Config, emit func(recorder.Event)) error {
					return actions.RunControlled(ctx, c, requests, emit)
				}
			}
			err := run(ctx, c, func(v recorder.Event) {
				mu.Lock()
				if v.Path == "" {
					v.Path = latest.Path
				}
				latest = v
				if pending {
					mu.Unlock()
					return
				}
				pending = true
				mu.Unlock()
				s.d.Dispatch(func() {
					mu.Lock()
					v := latest
					pending = false
					mu.Unlock()
					if !s.closed && a.job == id {
						s.applyRecordingEvent(v)
					}
				})
			})
			s.d.Dispatch(func() {
				if s.closed || a.job != id {
					return
				}
				a.running = false
				a.stopping = false
				a.paused, a.pausePending = false, false
				a.pauseRequests = nil
				a.cancel = nil
				if err != nil {
					a.pending = a.event.Path != ""
					a.status = "录制未完整完成：" + err.Error()
				} else if a.event.State == "completed" {
					a.pending = true
					a.status = "录制已结束，请选择保存位置"
					if a.event.Warning != "" {
						a.status = "录制提前结束，已保留可播放部分：" + a.event.Warning
					}
				} else {
					a.status = "已取消录制"
				}
				if a.pending {
					s.leaveCutout()
					s.page = "recorder"
				}
				if actions.End != nil {
					actions.End()
				}
				if err == nil && a.pending && !s.closed {
					s.saveRecording()
				}
			})
		}()
	})
}

func (s *Shell) applyRecordingEvent(v recorder.Event) {
	a := &s.recording
	if v.Path == "" {
		v.Path = a.event.Path
	}
	a.event = v
	switch v.State {
	case "prepared":
		a.status = "设备已准备，倒计时结束后开始录制"
	case "countdown":
		a.status = fmt.Sprintf("%d 秒后开始录制", v.Countdown)
	case "starting":
		a.status = "正在等待首帧…"
	case "started", "recording":
		if a.paused {
			a.paused = false
			a.pausePending = false
		}
		if !a.stopping {
			a.status = "正在录制 · " + recordingDuration(v.Elapsed)
			if v.Dropped > 0 {
				a.status += fmt.Sprintf(" · 跳帧 %d", v.Dropped)
			}
		}
	case "paused":
		a.paused = true
		if !a.pausePending || a.pauseTarget {
			a.pausePending = false
		}
		a.status = "已暂停 · " + recordingDuration(v.Elapsed)
		if a.pausePending {
			a.event.State = "resuming"
			a.status = "正在继续录制…"
		}
	case "resuming":
		a.status = "正在继续录制…"
	case "resumed":
		a.paused = false
		a.pausePending = false
		a.status = "正在录制 · " + recordingDuration(v.Elapsed)
	case "finalizing":
		a.status = "正在完成视频，请稍候…"
	case "completed":
		a.status = "录制已结束，正在准备保存"
	case "canceled":
		a.status = "已取消录制"
	case "failed":
		a.status = "录制失败：" + v.Code
	}
	if s.d.Recorder.Update != nil {
		if a.pausePending && a.pauseTarget && v.State == "recording" {
			a.event.State = "pausing"
			a.status = "正在暂停录制…"
		}
		s.d.Recorder.Update(a.event)
	}
}
func (s *Shell) stopRecording() {
	a := &s.recording
	if a.running && a.cancel != nil {
		a.stopping = true
		a.status = "正在停止并完成视频…"
		a.cancel()
	}
}
func (s *Shell) RecordingActive() bool { return s.recording.running }
func (s *Shell) StopRecording()        { s.stopRecording() }
func (s *Shell) ToggleRecordingPause() {
	a := &s.recording
	if s.closed || !a.running || a.stopping || a.pausePending || a.pauseRequests == nil || s.d.Recorder == nil || s.d.Recorder.RunControlled == nil {
		return
	}
	if a.event.State != "started" && a.event.State != "recording" && a.event.State != "resumed" && a.event.State != "paused" {
		return
	}
	a.pausePending = true
	a.pauseTarget = !a.paused
	state := "pausing"
	if a.paused {
		state = "resuming"
	}
	a.event.State = state
	recorder.QueuePause(a.pauseRequests, !a.paused)
	if s.d.Recorder.Update != nil {
		s.d.Recorder.Update(a.event)
	}
}
func (s *Shell) WaitRecording() { s.recordWorkers.Wait() }

func (s *Shell) RecordingNeedsAttention() bool {
	a := &s.recording
	return a.running || a.pending || a.saving || a.discarding || a.recovering
}
func (s *Shell) RequestRecordingSave() {
	if s.recording.recovering {
		if s.recording.cancel != nil {
			s.recording.cancel()
		}
		return
	}
	if s.recording.saving || s.recording.discarding {
		return
	}
	s.leaveCutout()
	s.page = "recorder"
	if s.recording.pending {
		s.saveRecording()
	}
}

func (s *Shell) saveRecording() {
	a := &s.recording
	if s.closed || a.running || !a.pending || a.saving || a.discarding || a.event.Path == "" || s.d.Recorder == nil || s.d.Recorder.Save == nil {
		return
	}
	s.closeRecordingPreview()
	a.saving = true
	a.saveJob++
	saveID := a.saveJob
	a.saveCopied, a.saveTotal = 0, 0
	a.saveCopying, a.saveStopping = false, false
	a.status = "请选择录像保存位置"
	incomplete := a.event.State != "completed"
	if incomplete {
		a.status = "请选择未完成文件的保留位置；此文件可能无法播放"
	}
	id := a.job
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	s.d.Recorder.Save(ctx, a.event.Path, incomplete, func(copied, total int64) {
		if s.closed || a.job != id || a.saveJob != saveID || !a.saving || a.saveStopping || copied < 0 || total < copied {
			return
		}
		a.saveCopying = true
		a.saveCopied, a.saveTotal = copied, total
		a.status = "正在保存录像…"
		if copied == total {
			a.status = "正在核验并提交文件，请稍候…"
		}
	}, func(path string, err error) {
		defer cancel()
		if s.closed || a.job != id || a.saveJob != saveID {
			return
		}
		a.cancel = nil
		a.saving = false
		a.saveCopying, a.saveStopping = false, false
		if errors.Is(err, context.Canceled) {
			a.status = "已取消保存，原录像仍保留，可再次保存"
			if incomplete {
				a.status = "已取消另存，未完成文件仍保留；可能无法播放"
			}
			return
		}
		if err != nil {
			a.status = "保存失败，本次录像仍保留：" + err.Error()
			return
		}
		if path == "" {
			a.status = "已取消保存，本次录像仍保留，可再次保存"
			if incomplete {
				a.status = "已取消另存，未完成文件仍保留；可能无法播放"
			}
			if a.event.Warning != "" {
				a.status += "；录制曾提前结束：" + a.event.Warning
			}
			return
		}
		a.pending = false
		a.event.Path = path
		if incomplete {
			a.event.State = "preserved"
			a.status = "未完成文件已保留；可能无法播放"
			return
		}
		a.status = "视频已保存，可播放或打开文件位置"
		if a.event.Warning != "" {
			a.status = "视频已保存，录制曾提前结束：" + a.event.Warning
		}
	})
}

func (s *Shell) cancelRecordingSave() {
	a := &s.recording
	if a.saving && a.saveCopying && !a.saveStopping && a.cancel != nil {
		a.saveStopping = true
		a.status = "正在取消保存，原录像将继续保留…"
		a.cancel()
	}
}

func (s *Shell) discardRecording() {
	a := &s.recording
	if s.closed || a.running || !a.pending || a.saving || a.discarding || s.d.Recorder == nil || s.d.Recorder.Discard == nil {
		return
	}
	s.closeRecordingPreview()
	a.confirmDiscard = false
	a.discarding = true
	a.status = "正在清理本次录像…"
	id := a.job
	s.d.Recorder.Discard(func() {
		if s.closed || a.job != id {
			return
		}
		a.discarding = false
		a.pending = false
		a.event = recorder.Event{}
		a.status = "已放弃本次录像"
	})
}

func (s *Shell) selectRecordingRegion() {
	a := &s.recording
	if a.running || a.loading || s.d.Recorder == nil || s.d.Recorder.Select == nil || a.selected < 0 || a.selected >= len(a.sources) {
		return
	}
	a.loading = true
	a.listJob++
	id := a.listJob
	s.d.Recorder.Select(context.Background(), a.sources[a.selected], s.dark, func(r image.Rectangle, err error) {
		if s.closed || a.listJob != id {
			return
		}
		a.loading = false
		if err != nil {
			a.status = err.Error()
			return
		}
		if !r.Empty() {
			a.crop = r
			a.status = fmt.Sprintf("已选择 %d×%d 像素区域", r.Dx(), r.Dy())
		}
	})
}

func (s *Shell) playRecording() {
	a := &s.recording
	if a.running || a.event.State != "completed" || a.event.Path == "" {
		return
	}
	if a.player != nil {
		a.player.Close()
		a.player = nil
		return
	}
	p, err := video.Open(a.event.Path)
	if err != nil {
		a.status = "无法打开视频回放"
		return
	}
	a.player = p
}

func (s *Shell) closeRecordingPreview() {
	if s.recording.player != nil {
		s.recording.player.Close()
		s.recording.player = nil
	}
}

// RecorderTheme also styles the native selection and control windows.
func RecorderTheme(dark bool) *ui.Theme { p := palette(dark); return &p.Theme }

func recordingDuration(d time.Duration) string {
	n := int(d / time.Second)
	return fmt.Sprintf("%02d:%02d:%02d", n/3600, n/60%60, n%60)
}

func (s *Shell) recorderPage(c *ui.Context, p Palette) {
	a := &s.recording
	ui.Column(c).Fill().Gap(12).Children(func() {
		ui.Row(c).Gap(12).Children(func() {
			header(c, "屏幕录制", "先录制，停止后再选择视频保存位置。")
			ui.Spacer(c)
			ui.Button(c, "返回工具中心").OnClick(func() { s.page = "tools" })
		})
		ui.Row(c).Gap(12).Children(func() {
			ui.Segmented(c, &a.mode, "全屏", "窗口", "区域").Disabled(a.running || a.loading).OnChange(func() { a.sources = nil; a.selected = -1; a.crop = image.Rectangle{}; s.refreshRecordingSources() })
			ui.Spacer(c)
			if a.recovering {
				ui.Button(c, "取消恢复").OnClick(func() {
					if a.cancel != nil {
						a.cancel()
					}
				})
			} else {
				ui.Button(c, "恢复录像").Disabled(a.running || a.loading || a.pending || a.saving || a.discarding || a.audioTesting || s.d.Recorder == nil || !s.d.Recorder.Supported || s.d.Recorder.Recover == nil).OnClick(s.recoverRecording)
			}
			ui.Button(c, "刷新录制源").Disabled(a.running || a.loading).OnClick(s.refreshRecordingSources)
		})
		ui.Row(c).Grow(1).MinHeight(0).Gap(16).AlignItems(ui.Stretch).Children(func() {
			panel(c.Key("recording-source"), p).Grow(1).MinWidth(0).Gap(12).Children(func() {
				ui.Text(c, "录制目标").FontSize(16).Bold()
				if a.player != nil {
					ui.Video(c, a.player).Grow(1).MinHeight(0).Fit(ui.Contain)
				} else {
					ui.Scroll(c).Grow(1).MinHeight(0).Gap(8).Children(func() {
						if len(a.sources) == 0 {
							ui.Text(c, "刷新列表以选择录制目标").TextColor(p.Theme.TextMuted)
						}
						for i, source := range a.sources {
							ui.Button(c.Key(fmt.Sprint(source.Handle)), source.Name).Label("选择录制目标 " + source.Name).Selected(a.selected == i).Disabled(a.running).Justify(ui.Start).OnClick(func() { a.selected = i; a.crop = image.Rectangle{} })
						}
					})
				}
				if a.mode == 2 {
					ui.Button(c, "框选录制区域").Disabled(a.running || a.loading || a.selected < 0).OnClick(s.selectRecordingRegion)
				}
				if !a.crop.Empty() {
					ui.Textf(c, "选区 %d × %d 像素", a.crop.Dx(), a.crop.Dy()).FontSize(12)
				}
				if a.pending {
					ui.Text(c, "本次录像尚未保存").FontSize(12).TextColor(p.Theme.TextMuted)
				} else if !a.running && a.event.State == "completed" && a.event.Path != "" {
					ui.Text(c, filepath.Base(a.event.Path)).SingleLine().Ellipsis("…").Tooltip(a.event.Path).FontSize(12).TextColor(p.Theme.TextMuted)
				}
			})
			panel(c.Key("recording-options"), p).Width(285).Shrink(0).Gap(8).Children(func() {
				ui.Text(c, "录制设置").FontSize(16).Bold()
				ui.Text(c, "声音录制").FontSize(12).TextColor(p.Theme.TextMuted)
				ui.Checkbox(c, &a.system, "系统声音").Disabled(a.running || a.audioTesting)
				ui.Checkbox(c, &a.mic, "麦克风").Disabled(a.running || a.audioTesting)
				ui.Button(c, "声音设备与检测").Disabled(a.running || s.d.Recorder == nil || s.d.Recorder.AudioDevices == nil).OnClick(s.openRecordingAudio)
				ui.Text(c, "系统声音包含该输出设备播放的所有应用。").FontSize(11).TextColor(p.Theme.TextMuted)
				ui.Divider(c)
				ui.Row(c).Gap(8).Children(func() {
					ui.Checkbox(c, &a.cursor, "录入鼠标指针").Disabled(a.running).Grow(1)
					ui.Button(c, "演示效果").Disabled(a.running).OnClick(func() { a.effectsOpen = true })
				})
				ui.Text(c, "开始前倒计时").FontSize(12)
				ui.Segmented(c, &a.countdown, "无", "3 秒", "5 秒").Disabled(a.running)
				ui.Button(c, fmt.Sprintf("%d fps · %s", []int{30, 60}[a.frameRate], []string{"节省空间", "均衡", "清晰"}[a.quality])).Label("录制参数").Disabled(a.running).OnClick(func() { a.qualityOpen = true })
				ui.Spacer(c)
				if s.d.Recorder == nil || !s.d.Recorder.Supported {
					ui.Text(c, "当前支持 Windows amd64").FontSize(12)
				}
				if !a.pending {
					ui.PrimaryButton(c, "开始录制").Disabled(a.saving || a.discarding || a.running || a.loading || a.audioTesting || a.selected < 0 || s.d.Recorder == nil || !s.d.Recorder.Supported).OnClick(s.startRecording)
					ui.Row(c).Gap(8).Children(func() {
						label := "暂停录制"
						if a.paused {
							label = "继续录制"
						}
						ui.Button(c, label).Grow(1).Disabled(!a.running || a.stopping || a.pausePending || s.d.Recorder == nil || s.d.Recorder.RunControlled == nil || (a.event.State != "started" && a.event.State != "recording" && a.event.State != "resumed" && a.event.State != "paused")).OnClick(s.ToggleRecordingPause)
						ui.Button(c, "停止并保存").Label("停止录制并保存").Grow(1).Disabled(!a.running || a.stopping).OnClick(s.stopRecording)
					})
				}
			})
		})
		if a.pending && !a.running {
			ui.Row(c).Gap(10).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					if a.saving && a.saveCopying {
						fraction := float64(0)
						if a.saveTotal > 0 {
							fraction = float64(a.saveCopied) / float64(a.saveTotal)
						}
						ui.Textf(c, "正在保存 %.1f / %.1f MiB · %.0f%%", float64(a.saveCopied)/(1<<20), float64(a.saveTotal)/(1<<20), fraction*100).FontSize(11).SingleLine().Ellipsis("…")
						ui.Progress(c, fraction).Label("录像保存进度")
					} else {
						ui.Text(c, "本次录像保留在当前会话，请保存或主动放弃。").FontSize(12)
					}
				})
				if a.saving && a.saveCopying {
					ui.Button(c, "取消保存").Disabled(a.saveStopping).OnClick(s.cancelRecordingSave)
				}
				label := "保存录像"
				if a.event.State != "completed" {
					label = "另存未完成文件"
				}
				ui.PrimaryButton(c, label).Disabled(a.saving || a.discarding || a.event.Path == "").OnClick(s.saveRecording)
				ui.Button(c, "放弃本次录像").Disabled(a.saving || a.discarding).OnClick(func() { a.confirmDiscard = true })
			})
		}

		ui.Row(c).Gap(10).Children(func() {
			ui.Text(c, a.status).Label("录屏状态").Role(ui.RoleStatus).SingleLine().Ellipsis("…").Tooltip(a.status).Grow(1).FontSize(12)
			if !a.running && !a.saving && !a.discarding && a.event.State == "completed" {
				label := "播放视频"
				if a.player != nil {
					label = "关闭回放"
				}
				ui.Button(c, label).OnClick(s.playRecording)
				ui.Button(c, "打开视频位置").Disabled(a.pending).OnClick(func() {
					if s.d.Recorder.Reveal != nil {
						s.d.Recorder.Reveal(a.event.Path)
					}
				})
			} else if !a.running && !a.saving && !a.discarding && a.event.State != "completed" && a.event.Path != "" {
				label := "查看未完成文件位置"
				if a.event.State == "preserved" {
					label = "打开保留文件位置"
				}
				ui.Button(c, label).OnClick(func() {
					if s.d.Recorder.Reveal != nil {
						s.d.Recorder.Reveal(a.event.Path)
					}
				})
			}
		})
	})
	ui.Modal(c, &a.confirmDiscard, func() {
		ui.Text(c, "放弃本次未保存的录像？").FontSize(18).Bold()
		ui.Text(c, "确认后将清理本次录像，无法恢复。").FontSize(12)
		ui.Row(c).Gap(10).Children(func() {
			ui.Button(c, "保留录像").OnClick(func() { a.confirmDiscard = false })
			ui.Button(c, "确认放弃录像").OnClick(s.discardRecording)
		})
	})
	s.recordingAudioDialog(c)
	ui.Modal(c, &a.qualityOpen, func() {
		ui.Text(c, "录制参数").FontSize(18).Bold()
		ui.Text(c, "帧率").FontSize(12)
		ui.Segmented(c, &a.frameRate, "30 fps", "60 fps").Disabled(a.running)
		ui.Text(c, "画质").FontSize(12)
		ui.Segmented(c, &a.quality, "节省空间", "均衡", "清晰").Disabled(a.running)
		ui.Text(c, "格式：MP4 · H.264；保持选区原始尺寸。").FontSize(12)
		ui.Checkbox(c, &a.fragmented, "增强异常恢复（分片 MP4）").Disabled(a.running)
		ui.Text(c, "定期提交完整片段；异常结束后可手动选择文件恢复。").FontSize(12)
		ui.Text(c, "60 fps 更流畅，也需要更高的编码性能与存储空间。").FontSize(12)
		ui.Button(c, "完成参数设置").OnClick(func() { a.qualityOpen = false })
	})
	ui.Modal(c, &a.effectsOpen, func() {
		ui.Text(c, "操作演示效果").FontSize(18).Bold()
		ui.Checkbox(c, &a.clicks, "显示鼠标点击动画").Disabled(a.running)
		ui.Text(c, "左键蓝色、右键橙色，点击后扩散淡出。").FontSize(12)
		ui.Checkbox(c, &a.keys, "显示快捷键字幕").Disabled(a.running)
		ui.Text(c, "显示 Ctrl / Alt / Win 组合及 F1–F24；不显示普通打字。").FontSize(12)
		ui.Text(c, "效果直接写入本次视频，不生成输入记录；默认关闭。").FontSize(12)
		ui.Button(c, "完成效果设置").OnClick(func() { a.effectsOpen = false })
	})

}

func (s *Shell) recoverRecording() {
	a := &s.recording
	if s.closed || a.running || a.loading || a.pending || a.saving || a.discarding || a.audioTesting || s.d.Recorder == nil || !s.d.Recorder.Supported || s.d.Recorder.Recover == nil {
		return
	}
	s.closeRecordingPreview()
	a.job++
	id := a.job
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.loading = true
	a.recovering = true
	a.status = "请选择要恢复的分片 MP4 文件"
	s.d.Recorder.Recover(ctx, func(e recorder.Event) {
		if s.closed || a.job != id || !a.recovering {
			return
		}
		a.status = "正在核验恢复的视频和声音…"
		if e.Total > 0 {
			a.status = fmt.Sprintf("正在提取完整片段 · %.0f%%", float64(e.Copied)*100/float64(e.Total))
		}
	}, func(e recorder.Event, err error) {
		defer cancel()
		if s.closed || a.job != id {
			return
		}
		a.loading = false
		a.recovering = false
		a.cancel = nil
		if errors.Is(err, context.Canceled) {
			a.status = "已取消恢复，原文件未改动"
		} else if err != nil {
			a.status = "恢复未完成，原文件未改动：" + err.Error()
		} else if e.Path == "" {
			a.status = "已取消恢复"
		} else {
			a.event = e
			a.pending = true
			a.status = "恢复核验完成，请选择保存位置"
			s.leaveCutout()
			s.page = "recorder"
		}
		if s.d.Recorder.End != nil {
			s.d.Recorder.End()
		}
		if err == nil && a.pending {
			s.saveRecording()
		}
	})
}
