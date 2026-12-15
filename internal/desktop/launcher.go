package desktop

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool"
)

func (s *Shell) categories() []string {
	var out []string
	for _, e := range s.d.Catalog {
		if !slices.Contains(out, e.Category) {
			out = append(out, e.Category)
		}
	}
	return out
}

func (s *Shell) showCollection(id string) {
	s.leaveCutout()
	s.closeRecordingPreview()
	s.PauseCustoms()
	if s.page == "ports" {
		s.leavePorts()
	}
	s.page, s.collection, s.query = "tools", id, ""
	s.catalogGrid.ScrollTo(0, ui.Start)
}

func (s *Shell) collectionTitle() string {
	switch s.collection {
	case "", "all":
		return "全部工具"
	case "favorites":
		return "我喜欢的"
	default:
		return s.collection
	}
}

func (s *Shell) breadcrumb() string {
	switch s.page {
	case "tools":
		return "工具中心  /  " + s.collectionTitle()
	case "workspace":
		if t, ok := s.d.Registry.Get(s.selected); ok {
			return "工具中心  /  " + t.Info().Category + "  /  " + t.Info().Name
		}
	case "capture", "capture-settings":
		return "工具中心  /  图像与屏幕  /  截图与标注"
	case "cutout":
		return "工具中心  /  图像与屏幕  /  图片去背景"
	case "directory":
		return "工具中心  /  文件与目录  /  文件分组"
	case "ports":
		return "工具中心  /  网络与连接  /  端口检测"
	case "customs":
		return "工具中心  /  文档与办公  /  报关单下载"
	case "recorder":
		return "工具中心  /  图像与屏幕  /  屏幕录制"
	case "settings":
		return "应用偏好  /  设置"
	case "about":
		return "关于  /  STools"
	}
	return "工具中心"
}

func (s *Shell) collectionNav(c *ui.Context, p Palette, id, label string, glyph *ui.SVG, count int) {
	active := s.collection == id && s.page != "settings" && s.page != "about"
	b := ui.ButtonBase(c.Key(id)).Height(40).Padding(10).Gap(10).Radius(8).Label(label).Selected(active)
	if active {
		b.Background(p.Selected).TextColor(p.Theme.Accent)
	} else if b.Hovered() {
		b.Background(p.Muted)
	}
	b.Children(func() {
		ui.Icon(c, glyph).Size(18, 18)
		ui.Text(c, label).FontSize(13).Grow(1)
		ui.Textf(c, "%d", count).FontSize(11).TextColor(p.Theme.TextMuted)
	}).OnClick(func() { s.showCollection(id) })
}

func (s *Shell) filteredEntries() []tool.Entry {
	f := tool.CatalogFilter{Query: s.query, FavoritesOnly: s.collection == "favorites", Favorites: s.prefs.Favorites}
	if s.collection != "all" && s.collection != "favorites" {
		f.Category = s.collection
	}
	entries := tool.FilterCatalog(s.d.Catalog, f)
	switch s.sortMode {
	case "name":
		slices.SortStableFunc(entries, func(a, b tool.Entry) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	case "frequent":
		slices.SortStableFunc(entries, func(a, b tool.Entry) int { return cmp.Compare(s.launchCounts[b.ID], s.launchCounts[a.ID]) })
	}
	return entries
}

func (s *Shell) tools(c *ui.Context, p Palette) {
	entries := s.filteredEntries()
	ui.Column(c).Fill().Gap(14).Children(func() {
		ui.Row(c).Height(48).Children(func() {
			ui.Column(c).Gap(4).Grow(1).Children(func() {
				ui.Text(c, s.collectionTitle()).FontSize(25).Bold()
				text := "找到合适的工具，让手边的事更简单。"
				if s.collection == "favorites" {
					text = "把喜欢的工具留在这里，下次更快找到。"
				} else if s.collection != "all" {
					text = "按需选择工具，专注完成一件事。"
				}
				ui.Text(c, text).FontSize(13).TextColor(p.Theme.TextMuted)
			})
			ui.Textf(c, "%02d", len(entries)).FontSize(28).TextColor(p.Theme.TextMuted)
		})
		ui.Row(c).Gap(10).Height(42).Children(func() {
			placeholder := "搜索名称、分类或关键词…"
			if s.collection != "all" {
				placeholder = "在" + s.collectionTitle() + "中搜索…"
			}
			ui.SearchField(c.Key("catalog-search"), &s.query).Label("搜索工具").Placeholder(placeholder).Bind(&s.searchHandle).FillHeight().Grow(1).
				OnChange(func() { s.catalogGrid.ScrollTo(0, ui.Start) }).OnSubmit(func() {
				if matches := s.filteredEntries(); len(matches) > 0 {
					s.launch(matches[0].ID)
				}
			})
			ui.Text(c, "Enter 启动首项").FontSize(11).TextColor(p.Theme.TextMuted)
		})
		if s.collection == "all" && strings.TrimSpace(s.query) == "" {
			s.frequentTools(c, p)
		}
		ui.Column(c).Grow(1).MinHeight(0).Gap(8).Children(func() {
			ui.Row(c).Height(24).Gap(8).Children(func() {
				title := "工具列表"
				if strings.TrimSpace(s.query) != "" {
					title = "搜索结果"
				}
				ui.Text(c, title).FontSize(14).Bold()
				ui.Textf(c, "%d 个工具", len(entries)).FontSize(12).TextColor(p.Theme.TextMuted).Grow(1)
				ui.PopoverMenuButton(c, "排序", func(m *ui.Menu) {
					for _, o := range []struct{ id, name string }{{"", "默认顺序"}, {"name", "名称排序"}, {"frequent", "常用优先"}} {
						if m.Item(o.name).Radio(s.sortMode == o.id).Chosen() {
							s.sortMode = o.id
							s.catalogGrid.ScrollTo(0, ui.Start)
						}
					}
				}).Height(26)
			})
			if len(entries) == 0 {
				s.launcherEmpty(c, p)
				return
			}
			// Virtualized from the outset: increasing the catalog does not grow
			// the outer page or build every offscreen card. IDs retain identity.
			s.catalogGrid.Key = func(i int) any { return entries[i].ID }
			s.catalogGrid.Label = func(i int) string { return entries[i].Name }
			ui.GridView(c.Key("catalog-grid"), &s.catalogGrid, len(entries), 248, 136, func(i int) {
				s.toolCard(c, p, entries[i])
			}).Grow(1).MinHeight(0).Label("工具列表")
		})
	})
}

func (s *Shell) frequentTools(c *ui.Context, p Palette) {
	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c).Height(20).Children(func() {
			ui.Text(c, "常用工具").FontSize(14).Bold().Grow(1)
			ui.Text(c, "常用先到手，工作更顺手").FontSize(11).TextColor(p.Theme.TextMuted).Tooltip("按本次会话的启动次数排序，尚未使用时显示推荐入口")
		})
		frequent := tool.Frequent(s.d.Catalog, s.launchCounts, 3)
		ui.Grid(c).Columns(max(1, len(frequent))).Gap(12).Children(func() {
			for _, e := range frequent {
				b := ui.ButtonBase(c.Key(e.ID)).Height(76).Padding(12).Gap(10).Radius(12).Background(p.Theme.Surface).Border(1, p.Theme.Border).Label("常用 · 启动 " + e.Name).Disabled(!s.canLaunch(e.ID))
				if b.Hovered() {
					b.Border(1, p.Theme.Accent).Background(p.Selected)
				}
				b.Children(func() {
					toolPlate(c, p, entryIcon(e), 32)
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, e.Name).FontSize(14).Bold().SingleLine().Ellipsis("…")
						ui.Text(c, e.Category).FontSize(11).TextColor(p.Theme.TextMuted).SingleLine()
					})
					ui.Icon(c, arrowRightIcon).Size(16, 16).TextColor(p.Theme.TextMuted)
				}).OnClick(func() { s.launch(e.ID) })
			}
		})
	})
}

func (s *Shell) toolCard(c *ui.Context, p Palette, e tool.Entry) {
	favorite := slices.Contains(s.prefs.Favorites, e.ID)
	card := ui.Column(c.Key(e.ID)).Fill().Padding(14).Gap(6).Radius(12).Background(p.Theme.Surface).Border(1, p.Theme.Border)
	if card.Hovered() {
		card.Border(1, p.Theme.Accent.Mix(p.Theme.Surface, .55))
	}
	card.Children(func() {
		ui.Row(c).Gap(10).Height(32).Children(func() {
			toolPlate(c, p, entryIcon(e), 30)
			ui.Text(c, e.Name).FontSize(15).Bold().Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			label := "收藏 " + e.Name
			if favorite {
				label = "取消收藏 " + e.Name
			}
			b := ui.ButtonBase(c.Key("favorite")).Label(label).Tooltip(label).Size(28, 28).Radius(8).Selected(favorite).TextColor(p.Theme.TextMuted)
			if favorite {
				b.Background(p.Selected).TextColor(p.Theme.Accent)
			} else if b.Hovered() {
				b.Background(p.Muted)
			}
			b.Children(func() { ui.Icon(c, starIcon).Size(17, 17) }).OnClick(func() { s.toggleFavorite(e.ID) })
		})
		ui.Text(c, e.Description).FontSize(12).TextColor(p.Theme.TextMuted).Grow(1).MaxLines(2).Ellipsis("…")
		ui.Row(c).Gap(8).Height(28).Children(func() {
			ui.Text(c, e.Category).FontSize(11).TextColor(p.Theme.TextMuted).Grow(1)
			ui.ButtonBase(c.Key("launch")).Label("启动 "+e.Name).Tooltip("启动 "+e.Name).Padding(4, 10).Height(28).Gap(5).Radius(6).Background(p.Selected).TextColor(p.Theme.Accent).Disabled(!s.canLaunch(e.ID)).Children(func() {
				ui.Text(c, "启动").FontSize(12)
				ui.Icon(c, arrowRightIcon).Size(13, 13)
			}).OnClick(func() { s.launch(e.ID) })
		})
	})
}

func (s *Shell) launcherEmpty(c *ui.Context, p Palette) {
	ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
		toolPlate(c, p, starIcon, 48)
		title, subtitle := "没有匹配的工具", "换个关键词，或清空搜索后再试。"
		if s.collection == "favorites" && strings.TrimSpace(s.query) == "" {
			title, subtitle = "把顺手的工具，留给下次", "点击工具卡片上的星标，就能在这里找到它。"
		}
		ui.Text(c, title).FontSize(18).Bold()
		ui.Text(c, subtitle).FontSize(13).TextColor(p.Theme.TextMuted)
		if strings.TrimSpace(s.query) != "" {
			ui.Button(c, "清空搜索").OnClick(func() { s.query = ""; s.catalogGrid.ScrollTo(0, ui.Start) })
		} else {
			ui.Button(c, "浏览全部工具").OnClick(func() { s.showCollection("all") })
		}
	})
}

func (s *Shell) canLaunch(id string) bool {
	id = tool.CanonicalID(id)
	if s.closed {
		return false
	}
	switch id {
	case tool.CutoutToolID:
		return s.d.Cutout != nil
	case tool.CaptureToolID, tool.GroupToolID, tool.PortsToolID, tool.CustomsToolID, tool.RecorderToolID:
		return true
	default:
		_, ok := s.d.Registry.Get(id)
		return ok && !s.busy
	}
}

func (s *Shell) launch(id string) {
	s.closeRecordingPreview()
	id = tool.CanonicalID(id)
	if !s.canLaunch(id) {
		return
	}
	s.launchCounts[id]++
	s.leaveCutout()
	s.PauseCustoms()
	if s.page == "ports" {
		s.leavePorts()
	}
	switch id {
	case tool.CutoutToolID:
		s.page = "cutout"
	case tool.CaptureToolID:
		if s.recording.running {
			s.launcherStatus = "请先停止录制，再使用截图选区"
			return
		}
		s.page = "capture"
	case tool.GroupToolID:
		s.page = "directory"
	case tool.PortsToolID:
		s.page = "ports"
	case tool.CustomsToolID:
		s.page = "customs"
	case tool.RecorderToolID:
		s.page = "recorder"
		if len(s.recording.sources) == 0 {
			s.refreshRecordingSources()
		}
	default:
		if s.selected != id {
			s.input, s.output, s.status, s.failed = "", "", "就绪", false
		}
		s.selected, s.page = id, "workspace"
	}
}

func (s *Shell) toggleFavorite(id string) {
	id = tool.CanonicalID(id)
	if s.closed {
		return
	}
	next := s.prefs.Clone()
	if i := slices.Index(next.Favorites, id); i >= 0 {
		next.Favorites = append(next.Favorites[:i], next.Favorites[i+1:]...)
	} else {
		if len(next.Favorites) >= 512 {
			s.launcherStatus = "收藏已达上限，请先取消部分收藏"
			return
		}
		next.Favorites = append(next.Favorites, id)
	}
	s.prefs = next
	s.favoriteSave++
	version := s.favoriteSave
	s.launcherStatus = "正在保存收藏…"
	s.d.SavePreferences(next.Clone(), func(err error) {
		if s.closed || s.favoriteSave != version {
			return
		}
		if err != nil {
			s.launcherStatus = "收藏保存失败，本次会话仍可使用"
		} else {
			s.launcherStatus = "收藏偏好已保存"
		}
	})
}

func toolPlate(c *ui.Context, p Palette, glyph *ui.SVG, size float32) {
	ui.Box(c).Size(size, size).Radius(9).Background(p.Muted).Center().Children(func() { ui.Icon(c, glyph).Size(size*.56, size*.56).TextColor(p.Theme.TextMuted) })
}

func entryIcon(e tool.Entry) *ui.SVG {
	switch e.ID {
	case tool.CustomsToolID:
		return documentIcon
	case tool.PortsToolID:
		return networkIcon
	case tool.CaptureToolID, tool.RecorderToolID, tool.CutoutToolID:
		return captureIcon
	case tool.GroupToolID:
		return folderIcon
	default:
		return dataIcon
	}
}
