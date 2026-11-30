package tool

import (
	"slices"
	"testing"
)

func TestCatalogSearchScopesAndRelevance(t *testing.T) {
	entries := []Entry{
		{Info: Info{ID: "image.annotate", Name: "图片标注", Description: "编辑截图", Category: "图像"}, Keywords: "annotate"},
		{Info: Info{ID: "screen.capture", Name: "截图", Category: "图像"}, Keywords: "screen capture screenshot"},
		{Info: Info{ID: "json.format", Name: "JSON 格式化", Category: "开发"}, Keywords: "format 校验"},
	}
	if got := FilterCatalog(entries, CatalogFilter{Query: " 截图 "}); len(got) != 2 || got[0].ID != "screen.capture" {
		t.Fatalf("name match must lead description match: %+v", got)
	}
	if got := FilterCatalog(entries, CatalogFilter{Query: "SCREEN Capture"}); len(got) != 1 || got[0].ID != "screen.capture" {
		t.Fatalf("alias AND/case search: %+v", got)
	}
	if got := FilterCatalog(entries, CatalogFilter{Query: "format 截图"}); len(got) != 0 {
		t.Fatal("all query words must match")
	}
	if got := FilterCatalog(entries, CatalogFilter{Category: "图像", FavoritesOnly: true, Favorites: []string{"removed.id", "json.format", "screen.capture"}}); len(got) != 1 || got[0].ID != "screen.capture" {
		t.Fatalf("category/favorite intersection: %+v", got)
	}
	if entries[0].ID != "image.annotate" {
		t.Fatal("search reordered the source catalog")
	}
}

func TestFrequentCatalogHasStableRecommendations(t *testing.T) {
	entries := []Entry{{Info: Info{ID: "a"}, QuickOrder: 2}, {Info: Info{ID: "b"}, QuickOrder: 1}, {Info: Info{ID: "c"}}}
	got := Frequent(entries, nil, 2)
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" {
		t.Fatalf("fallback recommendations: %+v", got)
	}
	got = Frequent(entries, map[string]int{"c": 8, "a": 3, "b": 3}, 20)
	if len(got) != 3 || got[0].ID != "c" || got[1].ID != "b" {
		t.Fatalf("frequency/stable tie: %+v", got)
	}
	if !slices.EqualFunc(entries, []Entry{{Info: Info{ID: "a"}}, {Info: Info{ID: "b"}}, {Info: Info{ID: "c"}}}, func(a, b Entry) bool { return a.ID == b.ID }) || len(Frequent(entries, nil, -1)) != 0 {
		t.Fatal("mutated catalog or invalid limit")
	}
}

func TestCaptureCatalogIsOneTool(t *testing.T) {
	r, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	entries := FilterCatalog(Entries(r), CatalogFilter{Category: "图像与屏幕", Query: "截图"})
	if len(entries) != 1 || entries[0].ID != CaptureToolID || entries[0].Name != "截图与标注" || entries[0].Category != "图像与屏幕" {
		t.Fatalf("capture operations were split into tools: %+v", entries)
	}
	for _, query := range []string{"区域截图", "延时", "剪贴板", "图片", "screenshot", "clipboard"} {
		if got := FilterCatalog(entries, CatalogFilter{Query: query}); len(got) != 1 || got[0].ID != CaptureToolID {
			t.Errorf("%q did not resolve to the unified tool: %+v", query, got)
		}
	}
}
