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
	"github.com/shiuoei/stools/internal/pdfcheck"
	"github.com/shiuoei/stools/internal/tabular"
	"github.com/shiuoei/stools/internal/testfixture"
	"github.com/shiuoei/stools/internal/tool"
	"github.com/shiuoei/stools/internal/tool/customs"
)

func customsFixture(t *testing.T) (*Shell, chan func(), string) {
	s, q := fixture(t)
	dir := t.TempDir()
	s.customs.directory = dir
	s.d.Customs = &CustomsActions{Downloads: dir, OpenURL: func(string) error { return nil }}
	t.Cleanup(func() {
		s.Close()
		done := make(chan struct{})
		go func() { s.WaitCustoms(); close(done) }()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case fn := <-q:
				fn()
			case <-done:
				return
			case <-timer.C:
				t.Error("customs worker did not exit")
				return
			}
		}
	})
	return s, q, dir
}
func settleCustoms(t *testing.T, s *Shell, tt *ui.Tester, q chan func()) {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for s.customs.running {
		select {
		case fn := <-q:
			fn()
			tt.Frame()
		case <-timer.C:
			t.Fatal("customs work did not finish")
		}
	}
	tt.Frame()
}
func awaitCustomItem(t *testing.T, s *Shell, tt *ui.Tester, q chan func(), index int) {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for s.customs.current != index {
		select {
		case fn := <-q:
			fn()
			tt.Frame()
		case <-timer.C:
			t.Fatal("customs item did not arrive")
		}
	}
	tt.Frame()
}
func TestCustomsWorkflowAndPausedAssociation(t *testing.T) {
	s, q, dir := customsFixture(t)
	path := filepath.Join(dir, "ids.csv")
	os.WriteFile(path, []byte("标题\n编号\nAB1234567890123456\nCD1234567890123456\n"), 0600)
	tt := ui.NewTester(s.View, 1280, 760)
	click(t, tt, "文档与办公")
	if got := s.filteredEntries(); len(got) != 1 || got[0].ID != tool.CustomsToolID {
		t.Fatal("customs must have exactly one tool entry")
	}
	click(t, tt, "启动 报关单下载")
	s.customs.file = path
	tt.Frame()
	click(t, tt, "重新读取")
	settleCustoms(t, s, tt, q)
	if len(s.customs.snapshot.Records) != 2 {
		t.Fatal("missing identifier preview")
	}
	click(t, tt, "开始处理")
	awaitCustomItem(t, s, tt, q, 0)
	click(t, tt, "确认处理")
	awaitCustomItem(t, s, tt, q, 1)
	pdf := filepath.Join(dir, "selected.pdf")
	os.WriteFile(pdf, testfixture.PDF(), 0600)
	s.d.Customs.Associate = func(ctx context.Context, done func(pdfcheck.Evidence, error)) {
		v, e := pdfcheck.Verify(ctx, dir, "selected.pdf")
		done(v, e)
	}
	click(t, tt, "关联当前 PDF")
	settleCustoms(t, s, tt, q)
	if s.customs.snapshot.Records[0].State != customs.Confirmed || s.customs.snapshot.Records[1].State != customs.Verified {
		t.Fatal("manual confirmation and verified PDF were mixed")
	}
	if len(s.prefs.Favorites) != 0 {
		t.Fatal("business state polluted preferences")
	}
}
func TestCustomsCancelAndStaleImport(t *testing.T) {
	s, q, dir := customsFixture(t)
	p, err := customs.Build(tabular.Data{Cells: []tabular.Cell{{Row: 3, Value: "AB1234567890123456"}}}, func() customs.Options { o := customs.DefaultOptions(); o.Directory = dir; return o }())
	if err != nil {
		t.Fatal(err)
	}
	snapshot := customs.NewSnapshot(p)
	s.customs.snapshot = &snapshot
	s.page = "customs"
	s.filterCustoms()
	tt := ui.NewTester(s.View, 1100, 680)
	click(t, tt, "开始处理")
	awaitCustomItem(t, s, tt, q, 0)
	click(t, tt, "暂停任务")
	click(t, tt, "停止任务")
	settleCustoms(t, s, tt, q)
	if !strings.Contains(s.customs.status, "停止") || s.customs.snapshot.Records[0].State != customs.NeedsReview {
		t.Fatal("cancelled manual waiting was not preserved for review")
	}
	_, err = runCustomWork(context.Background(), func(context.Context) (customsOutcome, error) { panic("private identifier") })
	if err == nil || strings.Contains(err.Error(), "private identifier") {
		t.Fatal("panic payload leaked")
	}
}
func TestPreviewCustoms(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, size := range []struct{ w, h int }{{1280, 760}, {1100, 680}} {
			for _, mode := range []string{"empty", "preview", "issues", "waiting", "advanced", "float"} {
				t.Run(fmt.Sprintf("%s/%dx%d/%s", theme, size.w, size.h, mode), func(t *testing.T) {
					s, _, dir := customsFixture(t)
					s.page, s.prefs.Theme, s.d.Version = "customs", theme, "0.7.0"
					a := &s.customs
					a.file = "C:\\Example\\编号清单.xlsx"
					if mode != "empty" && mode != "advanced" {
						o := customs.DefaultOptions()
						o.Directory = dir
						d := tabular.Data{File: "synthetic.xlsx", Sheet: "编号", Cells: []tabular.Cell{{Row: 3, Value: "AB1234567890123456"}, {Row: 4, Value: "CD1234567890123456"}}}
						if mode == "issues" {
							d.Cells = append(d.Cells, tabular.Cell{Row: 5, Value: "bad", Issue: "非文本编号，请核对原表"})
						}
						p, _ := customs.Build(d, o)
						snapshot := customs.NewSnapshot(p)
						a.snapshot = &snapshot
						a.data = &d
						s.filterCustoms()
						a.status = "合成预览数据，不包含实际业务编号"
						if mode == "waiting" {
							a.running, a.session = true, true
							a.current = 0
							a.snapshot.Records[0].State = customs.Waiting
						}
					}
					if mode == "advanced" {
						a.advanced = true
					}
					view := s.View
					width, height := size.w, size.h
					if mode == "float" {
						v := s.customFloat()
						v.Theme = theme
						v.Status = "等待本地 PDF"
						view = CustomsFloatView(&v, func(string) {})
						width, height = 360, 178
					}
					tt := ui.NewTester(view, width, height)
					tt.Frame()
					for _, node := range tt.AccessAll() {
						if node.Role != ui.RoleButton {
							continue
						}
						b := node.Bounds
						if b.X < 0 || b.Y < 0 || b.W <= 0 || b.H <= 0 || b.X+b.W > float32(width)+1 || b.Y+b.H > float32(height)+1 {
							t.Errorf("offscreen button %s: %+v", node.Name, b)
						}
					}
					if out := os.Getenv("STOOLS_PREVIEW_DIR"); out != "" {
						suffix := ""
						if size.w < 1280 {
							suffix = "-compact"
						}
						f, err := os.Create(filepath.Join(out, "customs-"+mode+"-"+theme+suffix+".png"))
						if err != nil {
							t.Fatal(err)
						}
						err = png.Encode(f, tt.Image())
						f.Close()
						if err != nil {
							t.Fatal(err)
						}
					}
				})
			}
		}
	}
}
