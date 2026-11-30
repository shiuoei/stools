package desktop

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/tool/directory"
)

func groupFixture(t *testing.T) (*Shell, chan func(), string) {
	t.Helper()
	s, queue := fixture(t)
	dir := t.TempDir()
	for _, name := range []string{"文档1.txt", "文档2.txt", "文档10.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.d.Directory = &DirectoryActions{Pick: func(_ context.Context, done func(string, error)) { done(dir, nil) }}
	t.Cleanup(func() { s.Close(); s.WaitDirectory() })
	return s, queue, dir
}

func settleDirectory(t *testing.T, s *Shell, tt *ui.Tester, queue chan func()) {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for s.group.running {
		select {
		case fn := <-queue:
			fn()
			tt.Frame()
		case <-deadline:
			t.Fatal("directory worker did not finish")
		}
	}
}

func TestDirectoryWorkflowAndAuxiliaryActions(t *testing.T) {
	s, queue, dir := groupFixture(t)
	exported := false
	s.d.Directory.Export = func(_ context.Context, p *directory.Plan, options directory.ExportOptions, done func(string, int, error)) {
		if p.Files() != 3 || !options.IncludeExt || !options.ExcelSafe {
			t.Fatal("wrong export snapshot")
		}
		exported = true
		done("", 0, nil) // native dialog cancellation must not write anything
	}
	tt := ui.NewTester(s.View, 1280, 760)
	click(t, tt, "文件与目录")
	if got := s.filteredEntries(); len(got) != 1 || got[0].Name != "文件分组" {
		t.Fatal("auxiliary actions became separate tools")
	}
	click(t, tt, "启动 文件分组")
	click(t, tt, "选择目录")
	if s.group.source != dir {
		t.Fatal("directory picker did not update input")
	}
	click(t, tt, "生成预览")
	settleDirectory(t, s, tt, queue)
	if s.group.plan == nil || len(s.group.rows) != 3 {
		t.Fatal("no grouping preview")
	}
	click(t, tt, "开始分组")
	settleDirectory(t, s, tt, queue)
	if !strings.Contains(s.group.status, "成功 3") {
		t.Fatal(s.group.status)
	}
	click(t, tt, "失败")
	if len(s.group.index) != 0 {
		t.Fatal("failed-only filter includes successful files")
	}
	click(t, tt, "全部")
	if len(s.group.index) != 3 {
		t.Fatal("filter did not restore stable file rows")
	}
	if _, err := os.Stat(filepath.Join(dir, "part_001/文档1.txt")); err != nil {
		t.Fatal("grouping did not copy a file")
	}
	click(t, tt, "导出清单")
	click(t, tt, "选择保存位置")
	if !exported || s.group.status != "导出已取消" {
		t.Fatal("save cancellation was not honored")
	}
	click(t, tt, "更多操作")
	if err := tt.ChooseMenuItem("清空指定目录…"); err != nil {
		t.Fatal(err)
	}
	click(t, tt, "永久清空（文件不进入回收站）")
	click(t, tt, "预览清空范围")
	settleDirectory(t, s, tt, queue)
	if s.group.clearPlan == nil || s.group.clearPlan.Files() != 6 {
		t.Fatal("clear preview did not include grouped copies")
	}
	click(t, tt, "清空确认文字")
	tt.Type("清空")
	click(t, tt, "确认清空")
	settleDirectory(t, s, tt, queue)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 || s.group.clearOpen {
		t.Fatal("clear helper did not preserve an empty root")
	}
}

func TestDirectoryStaleResultsAndInvalidation(t *testing.T) {
	s, queue, dir := groupFixture(t)
	s.page, s.group.source = "directory", dir
	tt := ui.NewTester(s.View, 1280, 760)
	s.previewDirectory()
	s.Close()
	s.WaitDirectory()
	for len(queue) > 0 {
		(<-queue)()
	}
	if s.group.plan != nil {
		t.Fatal("closed UI accepted a worker result")
	}
	_ = tt
}

func TestDirectoryPanicIsRedacted(t *testing.T) {
	_, err := runDirectoryWork(context.Background(), nil, func(context.Context, func(directory.Progress)) (directoryOutcome, error) { panic("private file data") })
	if err == nil || strings.Contains(err.Error(), "private file data") {
		t.Fatal("panic payload escaped the worker")
	}
}

func TestPreviewDirectory(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, size := range []struct{ w, h int }{{1280, 760}, {1100, 680}} {
			for _, mode := range []string{"empty", "preview", "export", "clear", "clear-ready"} {
				t.Run(fmt.Sprintf("%s/%dx%d/%s", theme, size.w, size.h, mode), func(t *testing.T) {
					s, queue, dir := groupFixture(t)
					s.d.Directory.CanRecycle = true
					s.page, s.prefs.Theme, s.group.source = "directory", theme, dir
					tt := ui.NewTester(s.View, size.w, size.h)
					if mode != "empty" {
						s.previewDirectory()
						settleDirectory(t, s, tt, queue)
					}
					if mode == "export" {
						s.group.exportOpen = true
					}
					if mode == "clear" || mode == "clear-ready" {
						s.group.clearOpen, s.group.clearTarget = true, dir
						if mode == "clear-ready" {
							plan, err := directory.BuildClear(context.Background(), dir, nil, nil)
							if err != nil {
								t.Fatal(err)
							}
							s.group.clearPlan = plan
						}
					}
					tt.Frame()
					for _, node := range tt.AccessAll() {
						if node.Role != ui.RoleButton {
							continue
						}
						r := node.Bounds
						if node.Name == "" || r.X < 0 || r.Y < 0 || r.W <= 0 || r.H <= 0 || r.X+r.W > float32(size.w)+1 || r.Y+r.H > float32(size.h)+1 {
							t.Errorf("offscreen button %s: %+v", node.Name, r)
						}
					}
					if out := os.Getenv("STOOLS_PREVIEW_DIR"); out != "" && size.w == 1280 {
						f, err := os.Create(filepath.Join(out, "directory-"+mode+"-"+theme+".png"))
						if err != nil {
							t.Fatal(err)
						}
						err = png.Encode(f, tt.Image())
						closeErr := f.Close()
						if err != nil || closeErr != nil {
							t.Fatalf("preview write %v %v", err, closeErr)
						}
					}
				})
			}
		}
	}
}
