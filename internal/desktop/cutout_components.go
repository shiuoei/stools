package desktop

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/cutoutpack"
)

type ComponentAction uint8

const (
	InspectComponent ComponentAction = iota
	CheckComponent
	DownloadComponent
	ImportComponent
	RepairComponent
	RollbackComponent
	RemoveComponent
)

func (s *Shell) cutoutProgress() cutoutpack.Progress {
	id, dispatch := s.cutout.job+1, s.d.Dispatch
	return func(stage string, n, total int64) {
		status := stage + "…"
		if total > 0 && stage == "正在下载组件" {
			status = fmt.Sprintf("%s　%.2f / %.2f MB　%.1f%%", stage, float64(n)/1e6, float64(total)/1e6, 100*float64(n)/float64(total))
		}
		dispatch(func() {
			a := &s.cutout
			if !s.closed && s.page == "cutout" && a.job == id && a.cancel != nil && a.status != "正在取消…" {
				a.status = status
			}
		})
	}
}
func (s *Shell) closeComponents() {
	a := &s.cutout
	a.managing = false
	a.confirm = false
	a.status = ""
}
func (s *Shell) manageCutout(op ComponentAction) {
	a := &s.cutout
	manage := s.d.Cutout.Manage
	if manage == nil || a.cancel != nil {
		return
	}
	a.confirm = false
	retry := !a.managing && a.missing && a.original != nil && (op == DownloadComponent || op == ImportComponent)
	status := [...]string{"正在读取组件信息…", "正在校验并自检…", "正在连接下载源…", "正在导入离线组件…", "正在修复组件…", "正在校验备份…", "正在移除组件…"}
	progress := s.cutoutProgress()
	s.cutoutJob(status[op], func(ctx context.Context, _ uint64) (cutoutResult, error) {
		info, e := manage(ctx, op, progress)
		return cutoutResult{component: info}, e
	}, func(a *cutoutState, r cutoutResult) {
		a.component = r.component
		if a.component.Ready || a.component.Development || a.component.Bundled {
			a.missing = false
		}
		a.status = [...]string{"", "校验与推理自检通过", "组件已安装", "离线组件已导入", "组件已修复", "已切换到上次安装的副本", "已移除缓存中的组件和下载片段"}[op]
		if retry {
			s.renderCutout(nil)
		}
	})
}

func (s *Shell) cutoutManager(c *ui.Context, p Palette, cancel func()) {
	a := &s.cutout
	busy := a.cancel != nil
	info := a.component
	label := "尚未安装"
	switch {
	case info.Recovered:
		label = "已自动使用备份，建议修复"
	case info.Ready:
		label = "已校验，可离线使用"
	case info.Development:
		label = "使用开发目录中的组件"
	case info.Copies > 0:
		label = "组件不完整，请修复或重新导入"
	case info.Bundled:
		label = "已找到随附离线包，首次处理时自动安装"
	case busy:
		label = "检查中"
	}
	panel(c, p).Gap(14).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "本地抠图组件").Bold().Grow(1)
			ui.Text(c, label).TextColor(p.Theme.TextMuted)
		})
		ui.Text(c, "U²-Netp  ·  ONNX Runtime 1.23.2  ·  Windows x64 CPU").TextColor(p.Theme.TextMuted)
		ui.Text(c, fmt.Sprintf("已安装 %d 份　占用 %.2f MB　下载缓存 %.2f MB", info.Copies, float64(info.Bytes)/1e6, float64(info.Partial)/1e6))
		ui.Row(c).Gap(8).Children(func() {
			if busy {
				ui.Button(c, "取消").OnClick(cancel)
			} else if a.confirm {
				ui.Text(c, "移除本机缓存中的所有抠图组件和下载片段？").Grow(1)
				ui.Button(c, "保留").OnClick(func() { a.confirm = false })
				ui.Button(c, "确认移除").OnClick(func() { s.manageCutout(RemoveComponent) })
			} else {
				if info.Bundled {
					ui.PrimaryButton(c, "从随附包安装").OnClick(func() { s.manageCutout(RepairComponent) })
				} else if !info.Ready {
					text := "下载组件（约 83 MB）"
					if info.Partial > 0 {
						text = "继续下载"
					}
					ui.PrimaryButton(c, text).OnClick(func() { s.manageCutout(DownloadComponent) })
				}
				ui.Button(c, "导入离线包").OnClick(func() { s.manageCutout(ImportComponent) })
				ui.Button(c, "校验").Disabled(!info.Ready).OnClick(func() { s.manageCutout(CheckComponent) })
				if info.Ready || info.Copies > 0 {
					ui.Button(c, "重新下载修复").Tooltip("从上游重新安装，约 83 MB").OnClick(func() { s.manageCutout(DownloadComponent) })
				}
				ui.Button(c, "回退").Disabled(!info.Backup).Tooltip("切换至上次校验通过的安装副本").OnClick(func() { s.manageCutout(RollbackComponent) })
				ui.Spacer(c)
				ui.Button(c, "移除").Disabled(info.Copies == 0 && info.Partial == 0).OnClick(func() { a.confirm = true })
			}
		})
		ui.Text(c, "图片仅在本机处理。移除不会删除随附的 ZIP、开发目录或已导出的图片。").FontSize(12).TextColor(p.Theme.TextMuted)
	})
	panel(c, p).Gap(12).Children(func() {
		ui.Text(c, "许可证与运行环境").Bold()
		ui.Row(c).Gap(8).Children(func() {
			for _, link := range [][2]string{
				{"ONNX Runtime", "https://github.com/microsoft/onnxruntime/blob/v1.23.2/LICENSE"},
				{"第三方声明", "https://github.com/microsoft/onnxruntime/blob/v1.23.2/ThirdPartyNotices.txt"},
				{"U²-Net", "https://github.com/xuebinqin/U-2-Net/blob/master/LICENSE"},
				{"rembg", "https://github.com/danielgatis/rembg/blob/main/LICENSE.txt"},
				{"VC++ 运行库说明", "https://learn.microsoft.com/zh-cn/cpp/windows/latest-supported-vc-redist"},
			} {
				ui.Button(c.Key(link[0]), link[0]).Tooltip("在浏览器中打开").OnClick(func() {
					if s.d.Cutout.OpenURL == nil || s.d.Cutout.OpenURL(link[1]) != nil {
						a.status = "无法打开浏览器"
					}
				})
			}
		})
	})
	ui.Text(c, a.status).Role(ui.RoleStatus).FontSize(13).TextColor(p.Theme.TextMuted)
	ui.Spacer(c)
}
