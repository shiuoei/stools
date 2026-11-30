//go:build !windows || !amd64

package winrec

import (
	"context"
	"errors"

	"github.com/shiuoei/stools/internal/tool/recorder"
)

func Run(context.Context, recorder.Config, func(recorder.Event)) error {
	return errors.New("录制引擎当前仅支持 Windows amd64")
}
func RunControlled(ctx context.Context, c recorder.Config, _ <-chan bool, emit func(recorder.Event)) error {
	return Run(ctx, c, emit)
}
func Recover(context.Context, recorder.Config, func(recorder.Event)) error {
	return errors.New("录像恢复当前仅支持 Windows amd64")
}

func Supported() bool { return false }
func AudioDevices(context.Context) ([]recorder.AudioDevice, error) {
	return nil, errors.New("声音设备选择当前仅支持 Windows amd64")
}
func TestAudio(context.Context, recorder.Config, func(recorder.Event)) error {
	return errors.New("声音检测当前仅支持 Windows amd64")
}
func Sources(context.Context, bool) ([]recorder.Source, error) {
	return nil, errors.New("录制引擎当前仅支持 Windows amd64")
}
