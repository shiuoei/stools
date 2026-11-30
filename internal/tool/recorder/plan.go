// Package recorder defines recording requests without depending on a UI or OS API.
package recorder

import (
	"errors"
	"image"
	"path/filepath"
	"strings"
	"time"
)

const ProtocolVersion = 6

// AudioDevice identifies an endpoint, independently of its localized label.
// An empty ID in Config selects the default endpoint at session startup.
type AudioDevice struct {
	ID    string
	Name  string
	Input bool
}

type Source struct {
	Kind    string `json:"kind"` // monitor or window
	Handle  uint64 `json:"handle"`
	PID     uint32 `json:"pid,omitempty"`
	Created uint64 `json:"created,omitempty"`
	Name    string `json:"name,omitempty"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
}

type Config struct {
	Source           Source          `json:"source"`
	Crop             image.Rectangle `json:"crop"` // local physical pixels; empty means the whole source
	FPS              int             `json:"fps"`
	Quality          string          `json:"quality,omitempty"`
	Fragmented       bool            `json:"fragmented,omitempty"`
	RecoverSource    string          `json:"recoverSource,omitempty"`
	Cursor           bool            `json:"cursor"`
	ClickEffects     bool            `json:"clickEffects,omitempty"`
	KeyEffects       bool            `json:"keyEffects,omitempty"`
	SystemAudio      bool            `json:"systemAudio"`
	Microphone       bool            `json:"microphone"`
	SystemDevice     string          `json:"systemDevice,omitempty"`
	MicrophoneDevice string          `json:"microphoneDevice,omitempty"`
	SystemVolume     *int            `json:"systemVolume,omitempty"`
	MicrophoneVolume *int            `json:"microphoneVolume,omitempty"`
	Countdown        int             `json:"countdown"`
	Output           string          `json:"output"`
}

func (c Config) ValidateRecovery() error {
	if !filepath.IsAbs(c.RecoverSource) || !filepath.IsAbs(c.Output) || !strings.EqualFold(filepath.Ext(c.RecoverSource), ".mp4") || !strings.EqualFold(filepath.Ext(c.Output), ".mp4") || strings.EqualFold(filepath.Clean(c.RecoverSource), filepath.Clean(c.Output)) || len(c.RecoverSource) > 32768 || len(c.Output) > 32768 || strings.ContainsRune(c.RecoverSource+c.Output, 0) {
		return errors.New("请选择不同的 MP4 原文件与恢复位置")
	}
	return nil
}

func (c Config) Validate() error {
	if err := c.ValidateAudio(); err != nil {
		return err
	}
	if (c.Source.Kind != "monitor" && c.Source.Kind != "window") || c.Source.Handle == 0 {
		return errors.New("请选择有效的显示器或窗口")
	}
	if c.Source.Width < 2 || c.Source.Height < 2 || c.Source.Width > 8192 || c.Source.Height > 8192 || int64(c.Source.Width)*int64(c.Source.Height) > 24_000_000 {
		return errors.New("录制源尺寸无效或超过限制")
	}
	if c.Source.Kind == "window" && (c.Source.PID == 0 || c.Source.Created == 0) {
		return errors.New("窗口身份无效，请刷新列表")
	}
	if c.FPS != 30 && c.FPS != 60 {
		return errors.New("请选择 30 或 60 fps")
	}
	if c.Quality != "" && c.Quality != "compact" && c.Quality != "balanced" && c.Quality != "high" {
		return errors.New("画质预设无效")
	}
	if c.Countdown < 0 || c.Countdown > 10 {
		return errors.New("倒计时必须为 0 至 10 秒")
	}
	if !filepath.IsAbs(c.Output) || !strings.EqualFold(filepath.Ext(c.Output), ".mp4") || strings.ContainsRune(c.Output, 0) {
		return errors.New("请选择 MP4 输出文件的绝对路径")
	}
	_, err := c.Rectangle()
	return err
}

func (c Config) ValidateAudio() error {
	for _, value := range []*int{c.SystemVolume, c.MicrophoneVolume} {
		if value != nil && (*value < 0 || *value > 200) {
			return errors.New("录制音量必须为 0 至 200%")
		}
	}
	for _, id := range []string{c.SystemDevice, c.MicrophoneDevice} {
		if len(id) > 4096 || strings.ContainsRune(id, 0) {
			return errors.New("声音设备标识无效，请刷新设备")
		}
	}
	return nil
}

// Bitrate uses the accepted output size, so small crops do not inherit a full
// monitor's bitrate. Presets bound encoder demand independently of UI labels.
func (c Config) Bitrate() (int, error) {
	if err := c.Validate(); err != nil {
		return 0, err
	}
	r, err := c.Rectangle()
	if err != nil {
		return 0, err
	}
	factor, minimum, maximum := int64(4), int64(2_000_000), int64(20_000_000)
	switch c.Quality {
	case "compact":
		factor, minimum, maximum = 2, 1_000_000, 12_000_000
	case "high":
		factor, minimum, maximum = 7, 3_000_000, 32_000_000
	}
	rate := int64(r.Dx()) * int64(r.Dy()) * factor * int64(c.FPS) / 30
	return int(min(max(rate, minimum), maximum*int64(c.FPS)/30)), nil
}

// GainPercent distinguishes an omitted volume (100%) from explicit mute (0%).
func GainPercent(value *int) int {
	if value == nil {
		return 100
	}
	return min(200, max(0, *value))
}

func (c Config) Rectangle() (image.Rectangle, error) {
	bounds := image.Rect(0, 0, c.Source.Width, c.Source.Height)
	r := c.Crop
	if r == (image.Rectangle{}) {
		r = bounds
	}
	if r.Empty() || !r.In(bounds) {
		return image.Rectangle{}, errors.New("选区必须完整位于录制源内")
	}
	// Round inward: never introduce pixels outside the accepted crop.
	r.Max.X -= r.Dx() % 2
	r.Max.Y -= r.Dy() % 2
	if r.Dx() < 2 || r.Dy() < 2 {
		return image.Rectangle{}, errors.New("选区至少需要 2×2 像素")
	}
	return r, nil
}

type Event struct {
	Copied          int64         `json:"copied,omitempty"`
	Total           int64         `json:"total,omitempty"`
	State           string        `json:"state"`
	Countdown       int           `json:"countdown,omitempty"`
	Elapsed         time.Duration `json:"elapsed,omitempty"`
	Frames          uint64        `json:"frames,omitempty"`
	Dropped         uint64        `json:"dropped,omitempty"`
	Width           int           `json:"width,omitempty"`
	Height          int           `json:"height,omitempty"`
	Path            string        `json:"path,omitempty"`
	Code            string        `json:"code,omitempty"`
	Warning         string        `json:"warning,omitempty"`
	SystemLevel     float64       `json:"systemLevel,omitempty"`
	MicrophoneLevel float64       `json:"microphoneLevel,omitempty"`
}

type Message struct {
	Version int     `json:"version"`
	Command string  `json:"command,omitempty"`
	Config  *Config `json:"config,omitempty"`
	Event   *Event  `json:"event,omitempty"`
}
