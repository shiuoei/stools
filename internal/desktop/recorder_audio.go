package desktop

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/recorder"
)

// Freeze scalar volume values with the selected endpoints. Workers never hold
// pointers into mutable slider state.
func (a *recorderState) audioConfig() recorder.Config {
	system, mic := int(math.Round(a.systemVolume)), int(math.Round(a.micVolume))
	return recorder.Config{SystemAudio: a.system, Microphone: a.mic, SystemDevice: a.systemID, MicrophoneDevice: a.micID, SystemVolume: &system, MicrophoneVolume: &mic}
}

func (s *Shell) openRecordingAudio() {
	if s.closed || s.recording.running {
		return
	}
	s.recording.audioOpen = true
	s.refreshRecordingAudio()
}

func (s *Shell) refreshRecordingAudio() {
	a := &s.recording
	if s.closed || a.running || a.audioLoading || a.audioTesting || s.d.Recorder == nil || s.d.Recorder.AudioDevices == nil {
		return
	}
	a.audioLoading = true
	a.audioListJob++
	id := a.audioListJob
	a.audioStatus = "正在读取可用设备…"
	s.recordWorkers.Add(1)
	go func() {
		defer s.recordWorkers.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		devices, err := s.d.Recorder.AudioDevices(ctx)
		s.d.Dispatch(func() {
			if s.closed || a.audioListJob != id {
				return
			}
			a.audioLoading = false
			if err != nil {
				a.audioStatus = err.Error()
				return
			}
			a.audioDevices = devices
			a.audioStatus = "设备已更新；点击检测，查看是否有声音"
		})
	}()
}

func (s *Shell) startRecordingAudioTest() {
	a := &s.recording
	if s.closed || a.running || a.audioTesting || a.audioLoading || s.d.Recorder == nil || s.d.Recorder.TestAudio == nil {
		return
	}
	if !a.system && !a.mic {
		a.audioStatus = "请先开启需要检测的声音源"
		return
	}
	a.audioTesting = true
	a.audioStopping = false
	a.systemLevel, a.micLevel = 0, 0
	a.audioStatus = "正在检测 5 秒：请播放声音或对麦克风讲话"
	a.audioTestJob++
	id := a.audioTestJob
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	a.audioCancel = cancel
	c := a.audioConfig()
	s.recordWorkers.Add(1)
	go func() {
		defer s.recordWorkers.Done()
		defer cancel()
		var systemPeak, micPeak float64
		err := s.d.Recorder.TestAudio(ctx, c, func(e recorder.Event) {
			systemPeak = max(systemPeak, e.SystemLevel)
			micPeak = max(micPeak, e.MicrophoneLevel)
			if e.State != "testing-audio" {
				return
			}
			s.d.Dispatch(func() {
				if s.closed || a.audioTestJob != id || !a.audioTesting || a.audioStopping {
					return
				}
				a.systemLevel, a.micLevel = e.SystemLevel, e.MicrophoneLevel
			})
		})
		s.d.Dispatch(func() {
			if s.closed || a.audioTestJob != id {
				return
			}
			a.audioTesting = false
			a.audioCancel = nil
			if a.audioStopping {
				a.audioStopping = false
				a.audioStatus = "已停止声音检测"
				return
			}
			if err != nil {
				a.audioStatus = "检测未完成：" + err.Error()
				return
			}
			if systemPeak == 0 && micPeak == 0 {
				a.audioStatus = "设备可打开，未检测到声音；请播放声音或讲话后重试"
			} else {
				a.audioStatus = "检测完成，已收到声音；未保存检测音频"
			}
		})
	}()
}

func (s *Shell) stopRecordingAudioTest() {
	a := &s.recording
	if a.audioCancel != nil {
		a.audioCancel()
		a.audioStopping = true
		a.audioStatus = "正在停止声音检测…"
	}
	a.systemLevel, a.micLevel = 0, 0
}

func recordingDeviceSelect(c *ui.Context, selected *string, devices []recorder.AudioDevice, input, disabled bool) {
	label := "使用系统默认设备"
	found := *selected == ""
	for _, d := range devices {
		if d.Input == input && d.ID == *selected {
			label = d.Name
			found = true
			break
		}
	}
	if !found {
		label = "所选设备不可用，请重新选择"
	}
	selectBox := ui.SelectBase(c, selected)
	name := "系统声音设备"
	if input {
		name = "麦克风设备"
	}
	selectBox.Trigger.Label(name).Disabled(disabled).Width(380).Padding(8, 10).Border(1, c.Theme().Border).Radius(6).Children(func() {
		ui.Text(c, label+" ▾").Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
	})
	selectBox.Popup(func(panel ui.Element) {
		panel.Width(380).MaxHeight(200).Padding(4).Background(c.Theme().Surface).Border(1, c.Theme().Border).Radius(6)
		ui.Scroll(c).MaxHeight(190).Children(func() {
			item := selectBox.Item("").Padding(8, 10).Radius(4)
			if item.Highlighted() {
				item.Background(c.Theme().Accent).TextColor(c.Theme().AccentText)
			}
			item.Children(func() { ui.Text(c, "使用系统默认设备") })
			for i, d := range devices {
				if d.Input != input {
					continue
				}
				item := selectBox.Item(d.ID).Padding(8, 10).Radius(4)
				if item.Highlighted() {
					item.Background(c.Theme().Accent).TextColor(c.Theme().AccentText)
				}
				// IDs carry selection; numbering distinguishes identical labels.
				item.Children(func() { ui.Text(c, fmt.Sprintf("%s · %d", d.Name, i+1)).SingleLine().Ellipsis("…") })
			}
		})
	})
}

func (s *Shell) recordingAudioDialog(c *ui.Context) {
	a := &s.recording
	modal := ui.Modal(c, &a.audioOpen, func() {
		ui.Text(c, "声音设备与检测").FontSize(18).Bold()
		ui.Text(c, "检测会采集 5 秒声音，只显示电平，不保存或回放。").FontSize(12)
		ui.Checkbox(c, &a.system, "检测与录制系统声音").Disabled(a.audioTesting)
		recordingDeviceSelect(c.Key("system-endpoint"), &a.systemID, a.audioDevices, false, a.audioTesting || a.audioLoading)
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, "音量").FontSize(12)
			ui.Slider(c, &a.systemVolume, 0, 200).Step(1).Grow(1).Label("系统声音音量").Disabled(a.audioTesting)
			ui.Textf(c, "%.0f%%", a.systemVolume).Width(44).FontSize(12)
		})
		ui.Progress(c, a.systemLevel).Label("系统声音电平")
		ui.Checkbox(c, &a.mic, "检测与录制麦克风").Disabled(a.audioTesting)
		recordingDeviceSelect(c.Key("microphone-endpoint"), &a.micID, a.audioDevices, true, a.audioTesting || a.audioLoading)
		ui.Row(c).Gap(8).Children(func() {
			ui.Text(c, "音量").FontSize(12)
			ui.Slider(c, &a.micVolume, 0, 200).Step(1).Grow(1).Label("麦克风音量").Disabled(a.audioTesting)
			ui.Textf(c, "%.0f%%", a.micVolume).Width(44).FontSize(12)
		})
		ui.Progress(c, a.micLevel).Label("麦克风电平")
		ui.Text(c, "0% 静音，100% 原音量；放大声音可能产生失真。").FontSize(12)
		ui.Text(c, a.audioStatus).FontSize(12).Role(ui.RoleStatus)
		ui.Row(c).Gap(8).Children(func() {
			ui.Button(c, "刷新声音设备").Disabled(a.audioTesting || a.audioLoading).OnClick(s.refreshRecordingAudio)
			if a.audioTesting {
				ui.Button(c, "停止检测").Disabled(a.audioStopping).OnClick(s.stopRecordingAudioTest)
			} else {
				ui.PrimaryButton(c, "检测声音（5 秒）").Disabled(a.audioLoading || s.d.Recorder == nil || s.d.Recorder.TestAudio == nil).OnClick(s.startRecordingAudioTest)
			}
			ui.Button(c, "完成声音设置").OnClick(func() { s.stopRecordingAudioTest(); a.audioOpen = false })
		})
	})
	if modal.Dismissed() {
		s.stopRecordingAudioTest()
	}
}
