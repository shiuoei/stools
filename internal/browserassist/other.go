//go:build !windows

package browserassist

import (
	"context"
	"errors"
)

func Supported() bool { return false }
func Inspect(uintptr) (Target, error) {
	return Target{}, errors.New("当前平台不支持浏览器窗口检查")
}
func List(context.Context) ([]Target, error) {
	return nil, errors.New("当前平台尚未适配浏览器辅助，手动模式可用")
}
func (Driver) Ready() bool { return false }
func (Driver) Prepare(context.Context) error {
	return errors.New("当前平台浏览器辅助不可用")
}
func (Driver) Navigate(context.Context, string) error {
	return errors.New("当前平台浏览器辅助不可用")
}
