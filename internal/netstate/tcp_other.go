//go:build !windows

package netstate

import (
	"context"
	"errors"
)

type Reader struct{}

func Supported() bool { return false }
func (*Reader) Read(context.Context) (Snapshot, error) {
	return Snapshot{}, errors.New("当前平台尚未适配本机 TCP 表；目标检测仍可使用")
}
