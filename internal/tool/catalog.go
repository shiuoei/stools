package tool

import (
	"cmp"
	"slices"
	"strings"
)

// CaptureToolID is shared by all screenshot and image-editing operations.
// Keep the existing editor ID so older favorites can migrate without loss.
const CaptureToolID = "image.annotate"
const GroupToolID = "files.group"
const PortsToolID = "network.ports"
const CustomsToolID = "customs.download"
const RecorderToolID = "screen.record"
const CutoutToolID = "image.cutout"

func CutoutEntry() Entry {
	return Entry{Info: Info{ID: CutoutToolID, Name: "图片去背景", Description: "在本机提取主体，复制或保存透明 PNG。", Category: "图像与屏幕"}, Keywords: "抠图 去背景 透明底 换底色 cutout remove background", QuickOrder: 7}
}

func CanonicalID(id string) string {
	switch id {
	case "screen.capture", "screen.delay", "image.clipboard":
		return CaptureToolID
	default:
		return id
	}
}

// CanonicalIDs merges legacy operation favorites while preserving their order.
func CanonicalIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		id = CanonicalID(id)
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// Entry describes a launchable capability, including native image workflows
// which do not implement the text-in/text-out Tool contract. It contains no UI.
type Entry struct {
	Info
	Keywords string
	// QuickOrder is the fallback recommendation order before a tool is used.
	QuickOrder int
}

// Entries builds the application's small, explicit catalog. Text tools are
// included automatically; native workflows have stable IDs and concrete routes.
func Entries(r *Registry) []Entry {
	var entries []Entry
	for _, t := range r.List() {
		e := Entry{Info: t.Info()}
		if e.ID == "json.format" {
			e.Keywords, e.QuickOrder = "json format compact validate escape 格式化 压缩 校验 转义 反转义 排序 缩进 数据 开发", 2
		}
		entries = append(entries, e)
	}
	return append(entries,
		Entry{Info: Info{ID: RecorderToolID, Name: "屏幕录制", Description: "录制屏幕、窗口或区域，支持系统声音与麦克风。", Category: "图像与屏幕"}, Keywords: "录屏 录像 屏幕录制 窗口录制 区域录制 视频 MP4 microphone screen recorder recording", QuickOrder: 6},
		Entry{Info: Info{ID: CustomsToolID, Name: "报关单下载", Description: "导入编号清单，借助浏览器获取 PDF 并核验结果。", Category: "文档与办公"}, Keywords: "报关单批量下载 报关单PDF下载 单一窗口下载 报关单 海关 单一窗口 PDF 批量 下载 Excel XLSX CSV 编号 customs batch download", QuickOrder: 5},
		Entry{Info: Info{ID: PortsToolID, Name: "端口检测", Description: "检测主机与网段的 TCP 端口，查看本机监听和连接情况。", Category: "网络与连接"}, Keywords: "端口 扫描 检测 局域网 网段 单机 多端口 监听 占用 进程 连接 监控 TCP port scan LAN network", QuickOrder: 4},
		Entry{Info: Info{ID: GroupToolID, Name: "文件分组", Description: "按指定数量将文件分组到子目录，支持复制或移动。", Category: "文件与目录"}, Keywords: "文件 分组 拆分 目录 文件夹 整理 批量 文件名 清单 导出 csv 清空 file group split directory", QuickOrder: 3},
		Entry{Info: Info{ID: CaptureToolID, Name: "截图与标注", Description: "区域或延时截图，导入与粘贴图片，统一标注和导出。", Category: "图像与屏幕"}, Keywords: "区域截图 延时截图 图片标注 剪贴板标注 截屏 定时 倒计时 编辑 标记 画笔 马赛克 OCR 识别 贴图 图床 粘贴 capture screenshot snip jietu image annotate clipboard paste delay", QuickOrder: 1},
	)
}

type CatalogFilter struct {
	Query         string
	Category      string
	FavoritesOnly bool
	Favorites     []string
}

// FilterCatalog matches every word, regardless of case. Names rank ahead of
// descriptions and aliases; equal matches retain the curated catalog order.
func FilterCatalog(entries []Entry, f CatalogFilter) []Entry {
	words := strings.Fields(strings.ToLower(f.Query))
	type match struct {
		entry Entry
		score int
	}
	var matches []match
	for _, e := range entries {
		if f.Category != "" && e.Category != f.Category || f.FavoritesOnly && !slices.Contains(f.Favorites, e.ID) {
			continue
		}
		name := strings.ToLower(e.Name)
		haystack := strings.ToLower(e.Name + " " + e.Description + " " + e.Category + " " + e.Keywords + " " + e.ID)
		score, found := 0, true
		for _, word := range words {
			if !strings.Contains(haystack, word) {
				found = false
				break
			}
			if name == word {
				score += 4
			} else if strings.Contains(name, word) {
				score += 2
			}
		}
		if found {
			matches = append(matches, match{e, score})
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.score, a.score) })
	out := make([]Entry, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.entry)
	}
	return out
}

// Frequent uses session-only launch counts; usage history is never persisted.
func Frequent(entries []Entry, counts map[string]int, limit int) []Entry {
	out := slices.Clone(entries)
	slices.SortStableFunc(out, func(a, b Entry) int {
		if n := cmp.Compare(counts[b.ID], counts[a.ID]); n != 0 {
			return n
		}
		priority := func(e Entry) int {
			if e.QuickOrder > 0 {
				return e.QuickOrder
			}
			return int(^uint(0) >> 1)
		}
		return cmp.Compare(priority(a), priority(b))
	})
	return out[:min(max(0, limit), len(out))]
}
