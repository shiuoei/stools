package desktop

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/capture"
	"github.com/shiuoei/stools/internal/settings"
	"github.com/shiuoei/stools/internal/tool"
)

func TestLauncherFavoritesSearchAndRestore(t *testing.T) {
	s, _ := fixture(t)
	var saved settings.Preferences
	s.d.SavePreferences = func(p settings.Preferences, done func(error)) { saved = p.Clone(); done(nil) }
	tt := ui.NewTester(s.View, 1280, 760)
	click(t, tt, "我喜欢的")
	if !tt.HasText("把顺手的工具，留给下次") {
		t.Fatal("missing favorite empty state")
	}
	click(t, tt, "浏览全部工具")
	click(t, tt, "收藏 JSON 格式化")
	if !slices.Equal(saved.Favorites, []string{"json.format"}) {
		t.Fatal("favorite was not persisted")
	}
	click(t, tt, "我喜欢的")
	if len(s.filteredEntries()) != 1 {
		t.Fatal("favorite shelf includes unselected tools")
	}
	click(t, tt, "启动 JSON 格式化")
	if s.page != "workspace" || s.launchCounts["json.format"] != 1 {
		t.Fatal("favorite entry did not launch")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	if s.page != "tools" || !tt.Focused("搜索工具") {
		t.Fatal("Ctrl/Cmd+K did not focus the catalog search")
	}
	tt.Type("  JSON format  ")
	if got := s.filteredEntries(); len(got) != 1 || got[0].ID != "json.format" {
		t.Fatalf("search aliases: %+v", got)
	}
	tt.Key(0, ui.KeyEnter)
	if s.page != "workspace" || s.launchCounts["json.format"] != 2 {
		t.Fatal("Enter did not launch the first result")
	}
	s.prefs = saved.Clone()
	s.showCollection("favorites")
	tt.Frame()
	click(t, tt, "取消收藏 JSON 格式化")
	if len(s.filteredEntries()) != 0 || len(saved.Favorites) != 0 {
		t.Fatal("unfavorite must update the shelf and disk snapshot")
	}
}

func TestLauncherCategoriesAndNativeRoutes(t *testing.T) {
	s, queue := fixture(t)
	var delay time.Duration
	var source string
	s.d.Capture = &CaptureActions{
		QuickSelect: func(_ context.Context, d time.Duration, _ settings.Preferences, done func(error)) {
			delay = d
			done(nil)
		},
		Import: func(_ context.Context, src, _ string, done func(*capture.Document, error)) {
			source = src
			done(testCaptureDocument(t), nil)
		},
	}
	tt := ui.NewTester(s.View, 1280, 760)
	click(t, tt, "图像与屏幕")
	if got := s.filteredEntries(); len(got) != 2 || !slices.ContainsFunc(got, func(e tool.Entry) bool { return e.ID == tool.CaptureToolID }) {
		t.Fatalf("category filter: %+v", got)
	}
	click(t, tt, "启动 截图与标注")
	if s.page != "capture" {
		t.Fatal("unified entry did not open the capture workspace")
	}
	click(t, tt, "延时 3 秒")
	if delay != 3*time.Second {
		t.Fatal("delay launch did not use its native flow")
	}
	if s.page != "capture" || s.launchCounts[tool.CaptureToolID] != 2 || len(s.launchCounts) != 1 {
		t.Fatal("capture operations must share one tool's usage count")
	}
	click(t, tt, "粘贴图片")
	settleCapture(t, s, tt, queue)
	if source != "clipboard" || s.capture.doc == nil {
		t.Fatal("clipboard launch did not import an image")
	}
	click(t, tt, "文本与数据")
	if len(s.filteredEntries()) != 1 || s.filteredEntries()[0].ID != "json.format" {
		t.Fatal("text category included image tools")
	}
}

func TestLauncherFavoriteLateSaveAndSnapshot(t *testing.T) {
	s, _ := fixture(t)
	var snapshots []settings.Preferences
	var callbacks []func(error)
	s.d.SavePreferences = func(p settings.Preferences, done func(error)) {
		snapshots = append(snapshots, p)
		callbacks = append(callbacks, done)
	}
	s.toggleFavorite("json.format")
	s.toggleFavorite("image.annotate")
	s.toggleFavorite("json.format")
	if !slices.Equal(snapshots[0].Favorites, []string{"json.format"}) || !slices.Equal(s.prefs.Favorites, []string{"image.annotate"}) {
		t.Fatal("later UI changes modified an enqueued snapshot")
	}
	callbacks[0](errors.New("old failure"))
	if s.launcherStatus != "正在保存收藏…" {
		t.Fatal("stale save callback changed the current status")
	}
	callbacks[2](errors.New("disk failure"))
	if s.launcherStatus != "收藏保存失败，本次会话仍可使用" || len(s.prefs.Favorites) != 1 {
		t.Fatal("failed save discarded the current session preference")
	}
}

func TestLauncherLargeCatalogSearchAndVirtualization(t *testing.T) {
	s, _ := fixture(t)
	for i := range 300 {
		s.d.Catalog = append(s.d.Catalog, tool.Entry{Info: tool.Info{ID: fmt.Sprintf("future.%03d", i), Name: fmt.Sprintf("测试工具 %03d", i), Description: "仅用于扩展容量测试", Category: "扩展分类"}})
	}
	tt := ui.NewTester(s.View, 1280, 760)
	if nodes := len(tt.AccessAll()); nodes > 450 {
		t.Fatalf("catalog built all offscreen cards: %d nodes", nodes)
	}
	click(t, tt, "扩展分类")
	click(t, tt, "搜索工具")
	tt.Type("测试工具 299")
	if got := s.filteredEntries(); len(got) != 1 || got[0].ID != "future.299" {
		t.Fatalf("large catalog lost a result: %+v", got)
	}
}

func TestPreviewLauncherCollections(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, mode := range []string{"favorites", "empty", "category", "search"} {
			t.Run(theme+"/"+mode, func(t *testing.T) {
				s, _ := fixture(t)
				s.prefs.Theme = theme
				s.d.Capture = previewCaptureActions(t)
				switch mode {
				case "favorites":
					s.prefs.Favorites = []string{"json.format", tool.CaptureToolID}
					s.showCollection("favorites")
				case "empty":
					s.showCollection("favorites")
				case "category":
					s.showCollection("图像与屏幕")
				case "search":
					s.query = "screenshot"
				}
				tt := ui.NewTester(s.View, 1280, 760)
				for _, a := range tt.AccessAll() {
					if a.Role == ui.RoleButton {
						r := a.Bounds
						if a.Name == "" || r.X < 0 || r.Y < 0 || r.X+r.W > 1281 || r.Y+r.H > 761 {
							t.Errorf("launcher control outside viewport: %s %+v", a.Name, r)
						}
					}
				}
				if dir := os.Getenv("STOOLS_PREVIEW_DIR"); dir != "" {
					f, err := os.Create(filepath.Join(dir, "launcher-"+mode+"-"+theme+".png"))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(f, tt.Image())
					closeErr := f.Close()
					if err != nil || closeErr != nil {
						t.Fatalf("write launcher preview: %v %v", err, closeErr)
					}
				}
			})
		}
	}
}
