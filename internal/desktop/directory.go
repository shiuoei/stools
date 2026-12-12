package desktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/directory"
)

type DirectoryActions struct {
	Pick        func(context.Context, func(string, error))
	Export      func(context.Context, *directory.Plan, directory.ExportOptions, func(string, int, error))
	NewRecycler func() (directory.Recycler, error)
	CanRecycle  bool
	Protected   []string
}

type directoryState struct {
	source, perFolder, status string
	mode, filter              int
	plan, clearPlan           *directory.Plan
	rows                      []directory.Row
	index                     []int
	table                     ui.ListState
	progress                  directory.Progress
	running                   bool
	executed                  bool
	job                       uint64
	cancel                    context.CancelFunc
	clearOpen, exportOpen     bool
	clearTarget, confirmation string
	permanent                 bool
	includeExt, excelSafe     bool
}

func newDirectoryState() directoryState {
	return directoryState{perFolder: "200", status: "选择源目录，生成分组预览后开始", includeExt: true, excelSafe: true}
}

type directoryOutcome struct {
	plan   *directory.Plan
	result *directory.Result
	path   string
}

// directoryWork owns one typed task and publishes at most one queued progress
// update. Workers never access UI state, elements or frame contexts.
func (s *Shell) directoryWork(stage string, fn func(context.Context, func(directory.Progress)) (directoryOutcome, error), done func(directoryOutcome, error)) {
	a := &s.group
	if s.closed || a.running {
		return
	}
	if a.cancel != nil {
		a.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.job++
	id, dispatch := a.job, s.d.Dispatch
	a.running, a.status = true, stage
	a.progress = directory.Progress{Stage: stage, Total: -1}
	s.directoryWorkers.Add(1)
	go func() {
		defer s.directoryWorkers.Done()
		defer cancel()
		var latest atomic.Pointer[directory.Progress]
		var pending atomic.Bool
		var last time.Time
		publish := func(p directory.Progress) {
			latest.Store(&p)
			if time.Since(last) < 100*time.Millisecond || !pending.CompareAndSwap(false, true) {
				return
			}
			last = time.Now()
			dispatch(func() {
				defer pending.Store(false)
				if s.closed || a.job != id || !a.running {
					return
				}
				if p := latest.Load(); p != nil {
					a.progress = *p
				}
			})
		}
		out, err := runDirectoryWork(ctx, publish, fn)
		if ctx.Err() != nil && err == nil {
			err = ctx.Err()
		}
		dispatch(func() {
			if s.closed || a.job != id {
				return
			}
			a.running = false
			done(out, err)
			s.notifyFilesSettled()
		})
	}()
}

func runDirectoryWork(ctx context.Context, progress func(directory.Progress), fn func(context.Context, func(directory.Progress)) (directoryOutcome, error)) (out directoryOutcome, err error) {
	defer func() {
		if recover() != nil {
			out = directoryOutcome{}
			err = errors.New("文件处理异常，部分内容可能已处理，请检查目录并重新预览")
		}
	}()
	return fn(ctx, progress)
}

// WaitDirectory is called after the native event loop, never from an input callback.
func (s *Shell) WaitDirectory() { s.directoryWorkers.Wait() }

func (s *Shell) invalidateDirectory() {
	a := &s.group
	a.plan, a.rows, a.index = nil, nil, nil
	a.executed = false
	a.status = "参数已更改，请重新生成预览"
}

func (s *Shell) setDirectoryRows(rows []directory.Row) {
	s.group.rows, s.group.filter = rows, 0
	s.filterDirectoryRows()
}

func (s *Shell) filterDirectoryRows() {
	a := &s.group
	a.index = a.index[:0]
	for i, row := range a.rows {
		if a.filter == 1 && row.Status != "跳过" || a.filter == 2 && row.Status != "失败" {
			continue
		}
		a.index = append(a.index, i)
	}
	a.table.ScrollTo(0, ui.Start)
}

func (s *Shell) previewDirectory() {
	a := &s.group
	n, err := strconv.Atoi(a.perFolder)
	if err != nil || n < 1 || n > 1_000_000 {
		a.status = "每组文件数应为 1 到 1000000 的整数"
		return
	}
	source, options := a.source, directory.Options{PerFolder: n, Move: a.mode == 1}
	s.invalidateDirectory()
	s.directoryWork("正在扫描目录…", func(ctx context.Context, progress func(directory.Progress)) (directoryOutcome, error) {
		plan, err := directory.BuildSplit(ctx, source, options, progress)
		return directoryOutcome{plan: plan}, err
	}, func(out directoryOutcome, err error) {
		if err != nil {
			a.status = operationError(err)
			return
		}
		a.plan, a.source = out.plan, out.plan.Directory()
		rows := make([]directory.Row, out.plan.Count())
		for i := range rows {
			rows[i] = out.plan.Row(i)
		}
		s.setDirectoryRows(rows)
		a.status = fmt.Sprintf("预览就绪 · %d 个文件 → %d 组 · %d 个子目录不参与分组", out.plan.Files(), out.plan.Groups(), out.plan.Dirs())
	})
}

func (s *Shell) executeDirectory() {
	a := &s.group
	if a.plan == nil || a.executed {
		return
	}
	plan := a.plan
	a.executed = true
	s.directoryWork("正在分组…", func(ctx context.Context, progress func(directory.Progress)) (directoryOutcome, error) {
		result, err := directory.ExecuteSplit(ctx, plan, progress)
		return directoryOutcome{result: &result}, err
	}, func(out directoryOutcome, err error) {
		if out.result != nil {
			s.setDirectoryRows(out.result.Rows)
			a.status = out.result.Summary()
		} else if err != nil {
			a.status = operationError(err)
		}
		if out.result != nil && err != nil && !errors.Is(err, context.Canceled) {
			a.status += " · " + operationError(err)
		}
		// Keep the immutable plan available for export after moving files.
		a.progress = directory.Progress{Done: plan.Count(), Total: plan.Count()}
	})
}

func operationError(err error) string {
	if errors.Is(err, context.Canceled) {
		return "操作已取消，已完成的内容保留"
	}
	return err.Error()
}

func (s *Shell) pickDirectory(target bool) {
	a := &s.group
	if a.running || s.d.Directory == nil || s.d.Directory.Pick == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	if a.cancel != nil {
		a.cancel()
	}
	a.cancel = cancel
	a.job++
	a.running = true
	id := a.job
	s.d.Directory.Pick(ctx, func(path string, err error) {
		if s.closed || a.job != id {
			return
		}
		defer s.notifyFilesSettled()
		a.running = false
		cancel()
		if err != nil {
			a.status = operationError(err)
			return
		}
		if path == "" {
			return
		}
		if target {
			a.clearTarget, a.confirmation, a.clearPlan = path, "", nil
		} else {
			a.source = path
			s.invalidateDirectory()
		}
	})
}

func (s *Shell) exportDirectory() {
	a := &s.group
	if a.running || a.plan == nil || s.d.Directory == nil || s.d.Directory.Export == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	if a.cancel != nil {
		a.cancel()
	}
	a.cancel = cancel
	a.job++
	a.running = true
	a.exportOpen = false
	a.status = "正在导出文件名清单…"
	id := a.job
	s.d.Directory.Export(ctx, a.plan, directory.ExportOptions{IncludeExt: a.includeExt, ExcelSafe: a.excelSafe}, func(path string, count int, err error) {
		if s.closed || a.job != id {
			return
		}
		defer s.notifyFilesSettled()
		a.running = false
		cancel()
		if err != nil {
			a.status = operationError(err)
		} else if path == "" {
			a.status = "导出已取消"
		} else {
			a.status = fmt.Sprintf("已导出 %d 个文件名 · %s", count, path)
		}
	})
}

func (s *Shell) previewClearDirectory() {
	a := &s.group
	if s.d.Directory == nil {
		return
	}
	target, protected := a.clearTarget, append([]string(nil), s.d.Directory.Protected...)
	a.clearPlan, a.confirmation = nil, ""
	s.directoryWork("正在预览清空范围…", func(ctx context.Context, progress func(directory.Progress)) (directoryOutcome, error) {
		plan, err := directory.BuildClear(ctx, target, protected, progress)
		return directoryOutcome{plan: plan}, err
	}, func(out directoryOutcome, err error) {
		if err != nil {
			a.status = operationError(err)
			return
		}
		a.clearPlan, a.clearTarget = out.plan, out.plan.Directory()
		a.status = "清空预览就绪，请核对目录后确认"
	})
}

func (s *Shell) clearDirectory() {
	a := &s.group
	if a.clearPlan == nil || a.confirmation != "清空" || s.d.Directory == nil {
		return
	}
	plan, permanent, actions := a.clearPlan, a.permanent, s.d.Directory
	protected := append([]string(nil), actions.Protected...)
	s.directoryWork("正在清空指定目录…", func(ctx context.Context, progress func(directory.Progress)) (directoryOutcome, error) {
		var recycler directory.Recycler
		if !permanent {
			if !actions.CanRecycle || actions.NewRecycler == nil {
				return directoryOutcome{}, errors.New("此平台回收站不可用，请明确选择永久清空")
			}
			var err error
			recycler, err = actions.NewRecycler()
			if err != nil {
				return directoryOutcome{}, err
			}
			defer recycler.Close()
		}
		result, err := directory.ExecuteClear(ctx, plan, protected, recycler, progress)
		return directoryOutcome{result: &result}, err
	}, func(out directoryOutcome, err error) {
		a.confirmation, a.clearPlan = "", nil
		if out.result != nil {
			s.invalidateDirectory()
			s.setDirectoryRows(out.result.Rows)
			a.status = fmt.Sprintf("%s · 实际移除 %d 个文件、%d 个空目录", out.result.Summary(), out.result.RemovedFiles, out.result.RemovedDirs)
			a.clearOpen = false
		}
		if err != nil {
			if out.result == nil {
				a.status = operationError(err)
			} else {
				a.status += " · " + operationError(err)
			}
		}
	})
}

func (s *Shell) directoryPage(c *ui.Context, p Palette) {
	a := &s.group
	ui.Column(c).Fill().Gap(14).Children(func() {
		ui.Row(c).Children(func() {
			header(c, "文件分组", "按指定数量将文件分组到子目录，支持复制或移动。")
			ui.Spacer(c)
			ui.Button(c, "返回工具中心").OnClick(func() { s.page = "tools" })
		})
		zone := ui.Row(c).Gap(8).Children(func() {
			ui.TextInput(c, &a.source).Label("分组源目录").Tooltip(a.source).Placeholder("选择目录，或将文件夹拖入此处").Height(38).Grow(1).Disabled(a.running).OnChange(s.invalidateDirectory)
			ui.Button(c, "选择目录").Height(38).Disabled(a.running || s.d.Directory == nil).OnClick(func() { s.pickDirectory(false) })
		})
		if paths := zone.DroppedFiles(); len(paths) > 0 && !a.running {
			paths = append([]string(nil), paths...)
			s.directoryWork("正在读取拖入的目录…", func(ctx context.Context, _ func(directory.Progress)) (directoryOutcome, error) {
				path, err := directory.InputDirectory(paths)
				return directoryOutcome{path: path}, err
			}, func(out directoryOutcome, err error) {
				if err != nil {
					a.status = operationError(err)
				} else {
					a.source = out.path
					s.invalidateDirectory()
				}
			})
		}
		ui.Row(c).Grow(1).MinHeight(0).Gap(16).AlignItems(ui.Stretch).Children(func() {
			panel(c.Key("group-options"), p).Width(236).Shrink(0).Gap(12).Children(func() {
				ui.Text(c, "分组规则").FontSize(16).Bold()
				ui.Text(c, "每组文件数").FontSize(12).TextColor(p.Theme.TextMuted)
				ui.TextInput(c, &a.perFolder).Label("每组文件数").Height(34).Disabled(a.running).OnChange(s.invalidateDirectory)
				ui.Segmented(c, &a.mode, "复制", "移动").Disabled(a.running).OnChange(s.invalidateDirectory)
				ui.Divider(c)
				ui.Text(c, "仅处理当前层文件").FontSize(13)
				ui.Text(c, "按文件名自然排序\n生成 part_001、part_002…\n重名目标跳过，不覆盖").FontSize(12).TextColor(p.Theme.TextMuted)
				ui.Spacer(c)
				ui.PopoverMenuButton(c, "更多操作", func(m *ui.Menu) {
					if m.Item("导出文件名清单").Disabled(a.plan == nil).Chosen() {
						a.exportOpen = true
					}
					m.Separator()
					if m.Item("清空指定目录…").Disabled(s.d.Directory == nil).Chosen() {
						a.clearTarget, a.confirmation, a.clearPlan, a.permanent = a.source, "", nil, false
						a.clearOpen = true
					}
				}).Disabled(a.running)
			})
			ui.Column(c.Key("group-preview")).Grow(1).MinWidth(0).MinHeight(0).Padding(16).Gap(10).Radius(12).Background(p.Theme.Surface).Border(1, p.Theme.Border).Children(func() {
				ui.Row(c).Gap(8).Children(func() {
					ui.Text(c, "分组预览与结果").FontSize(15).Bold().Grow(1)
					ui.Button(c, "导出清单").Height(28).Disabled(a.plan == nil || a.running || s.d.Directory == nil).OnClick(func() { a.exportOpen = true })
				})
				if a.plan != nil {
					ui.Textf(c, "%d 个文件  ·  %d 组  ·  %s", a.plan.Files(), a.plan.Groups(), fileSize(a.plan.Bytes())).FontSize(12).TextColor(p.Theme.TextMuted)
				}
				ui.Segmented(c, &a.filter, "全部", "跳过", "失败").OnChange(s.filterDirectoryRows)
				if len(a.index) == 0 {
					ui.Column(c).Grow(1).Center().Gap(8).Children(func() {
						ui.Icon(c, folderIcon).Size(34, 34).TextColor(p.Theme.TextMuted)
						title, subtitle := "预览后，再开始分组", "这里显示文件、目标分组与处理状态"
						if a.plan != nil || len(a.rows) > 0 {
							title, subtitle = "没有符合条件的项目", "可切换筛选条件，或重新选择目录"
						}
						if a.plan != nil && a.plan.Files() == 0 && a.filter == 0 {
							title, subtitle = "当前目录没有可分组文件", "只处理当前层文件，子目录不递归分组"
						}
						ui.Text(c, title).FontSize(16).Bold()
						ui.Text(c, subtitle).FontSize(12).TextColor(p.Theme.TextMuted)
					})
				} else {
					a.table.Key = func(i int) any { return a.rows[a.index[i]].Name }
					a.table.Label = func(i int) string { return a.rows[a.index[i]].Name }
					cols := []ui.TableColumn{{Title: "文件名"}, {Title: "目标分组", Width: 110}, {Title: "状态", Width: 60}}
					ui.Table(c, &a.table, cols, len(a.index), func(i, col int) {
						r := a.rows[a.index[i]]
						text := r.Name
						if col == 1 {
							text = ""
							if r.Target != "" {
								text = filepath.Dir(r.Target)
							}
						}
						if col == 2 {
							text = r.Status
						}
						ui.Text(c, text).FontSize(12).SingleLine().Ellipsis("…").Tooltip(r.Name + "\n" + r.Target + "\n" + r.Detail)
					}).Grow(1).MinHeight(0).Label("文件分组预览")
				}
			})
		})
		if a.running {
			value := float64(-1)
			if a.progress.Total > 0 {
				value = float64(a.progress.Done) / float64(a.progress.Total)
			}
			ui.Progress(c, value).Label("文件处理进度").Height(5)
		}
		ui.Row(c).Gap(8).Children(func() {
			ui.Button(c, "生成预览").Disabled(a.running || a.source == "").OnClick(s.previewDirectory)
			ui.PrimaryButton(c, "开始分组").Disabled(a.running || a.executed || a.plan == nil || a.plan.Files() == 0).OnClick(s.executeDirectory)
			ui.Button(c, "取消处理").Disabled(!a.running).OnClick(func() {
				if a.cancel != nil {
					a.cancel()
					a.status = "正在停止，等待当前文件操作返回…"
				}
			})
			ui.Spacer(c)
			ui.Button(c, "打开源目录").Disabled(a.source == "").OnClick(func() { s.openPath(a.source) })
		})
		ui.Text(c, a.status).Role(ui.RoleStatus).FontSize(12).TextColor(p.Theme.TextMuted).SingleLine().Ellipsis("…").Tooltip(a.status)
	})
	s.directoryDialogs(c, p)
}

func fileSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	if n < 1<<30 {
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
}

func (s *Shell) directoryDialogs(c *ui.Context, p Palette) {
	a := &s.group
	ui.Modal(c, &a.exportOpen, func() {
		ui.Text(c, "导出文件名清单").FontSize(18).Bold()
		ui.Text(c, "导出本次分组计划，移动文件后也可使用。").TextColor(p.Theme.TextMuted)
		ui.Checkbox(c, &a.includeExt, "包含扩展名")
		ui.Checkbox(c, &a.excelSafe, "Excel 安全模式（将公式开头视为文本）")
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			ui.Button(c, "取消导出").OnClick(func() { a.exportOpen = false })
			ui.PrimaryButton(c, "选择保存位置").OnClick(s.exportDirectory)
		})
	})
	modal := ui.Modal(c, &a.clearOpen, func() {
		ui.Text(c, "清空指定目录").FontSize(18).Bold()
		ui.Text(c, "仅处理预览内容，保留所选目录本身。").TextColor(p.Theme.TextMuted)
		ui.Row(c).Width(570).Gap(8).Children(func() {
			ui.TextInput(c, &a.clearTarget).Label("清空目标目录").Grow(1).Disabled(a.running).OnChange(func() { a.clearPlan, a.confirmation = nil, "" })
			ui.Button(c, "选择清空目录").Disabled(a.running).OnClick(func() { s.pickDirectory(true) })
		})
		ui.Checkbox(c, &a.permanent, "永久清空（文件不进入回收站）").Disabled(a.running).OnClick(func() { a.confirmation = "" })
		ui.Text(c, "默认文件移入回收站；仅移除已空子目录。链接跳过。").FontSize(12).TextColor(p.Theme.TextMuted)
		if s.d.Directory != nil && !s.d.Directory.CanRecycle && !a.permanent {
			ui.Text(c, "当前平台回收站不可用，可明确选择永久清空。").FontSize(12).TextColor(p.Theme.TextMuted)
		}
		ui.Button(c, "预览清空范围").Disabled(a.running || a.clearTarget == "").OnClick(s.previewClearDirectory)
		if a.clearPlan != nil {
			ui.Textf(c, "%d 个文件 · %d 个子目录 · %s · 跳过 %d 项链接/特殊文件", a.clearPlan.Files(), a.clearPlan.Dirs(), fileSize(a.clearPlan.Bytes()), a.clearPlan.Ignored()).FontSize(13)
			ui.TextInput(c, &a.confirmation).Label("清空确认文字").Placeholder("核对目录，输入：清空").Disabled(a.running)
		}
		ui.Text(c, a.status).Role(ui.RoleStatus).MaxLines(2).TextColor(p.Theme.TextMuted).FontSize(12)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			ui.Button(c, "返回文件分组").Disabled(a.running).OnClick(func() { a.clearOpen = false })
			ui.Button(c, "停止清空").Disabled(!a.running).OnClick(func() {
				if a.cancel != nil {
					a.cancel()
					a.status = "正在停止，等待当前系统操作返回…"
				}
			})
			ui.Button(c, "确认清空").Background(p.Theme.Danger).TextColor(p.Theme.AccentText).Disabled(a.running || a.clearPlan == nil || a.confirmation != "清空" || s.d.Directory == nil || (!a.permanent && !s.d.Directory.CanRecycle)).OnClick(s.clearDirectory)
		})
	})
	if modal.Dismissed() && a.running {
		a.clearOpen = true
	}
}
