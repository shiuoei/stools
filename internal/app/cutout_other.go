//go:build !windows || !amd64

package app

import (
	"github.com/egoist/mygo"
	"github.com/shiuoei/stools/internal/desktop"
)

func cutoutActions(**mygo.Window) *desktop.CutoutActions {
	return &desktop.CutoutActions{Unavailable: "本地抠图目前仅支持 Windows x64，当前平台无法安装组件。"}
}
