package desktop

import (
	"context"
	"fmt"
	"image/png"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/shiuoei/stools/internal/netstate"
	"github.com/shiuoei/stools/internal/tool"
	"github.com/shiuoei/stools/internal/tool/portscan"
)

type portDialFunc func(context.Context, string, string) (net.Conn, error)

func (f portDialFunc) DialContext(c context.Context, n, a string) (net.Conn, error) {
	return f(c, n, a)
}

type localSourceFunc func(context.Context) (netstate.Snapshot, error)

func (f localSourceFunc) Read(c context.Context) (netstate.Snapshot, error) { return f(c) }
func portFixture(t *testing.T) (*Shell, chan func()) {
	s, q := fixture(t)
	s.d.Version = "0.6.0"
	s.d.Ports = &PortActions{Engine: portscan.Engine{Dialer: portDialFunc(func(context.Context, string, string) (net.Conn, error) { return nil, syscall.ECONNREFUSED })}, LocalSupported: true, Local: localSourceFunc(func(context.Context) (netstate.Snapshot, error) { return syntheticTCP(), nil })}
	t.Cleanup(func() {
		s.Close()
		done := make(chan struct{})
		go func() { s.WaitPorts(); close(done) }()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case fn := <-q:
				fn()
			case <-done:
				return
			case <-timer.C:
				t.Error("port workers did not exit")
				return
			}
		}
	})
	return s, q
}
func settlePorts(t *testing.T, s *Shell, tt *ui.Tester, q chan func()) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for s.ports.running || s.ports.filtering {
		select {
		case fn := <-q:
			fn()
			tt.Frame()
		case <-deadline.C:
			t.Fatal("port work did not settle")
		}
	}
	tt.Frame()
}
func syntheticTCP() netstate.Snapshot {
	return netstate.Snapshot{At: time.Date(2026, 11, 28, 12, 0, 0, 0, time.Local), Rows: []netstate.Row{
		{Local: netip.MustParseAddrPort("0.0.0.0:8080"), State: netstate.Listening, PID: 1234, Name: "example.exe"},
		{Local: netip.MustParseAddrPort("192.0.2.10:8080"), Remote: netip.MustParseAddrPort("192.0.2.20:54321"), State: netstate.Established, PID: 1234, Name: "example.exe"},
		{Local: netip.MustParseAddrPort("[::]:443"), State: netstate.Listening, PID: 1235, Name: "web.exe"},
	}}
}
func TestPortWorkflowAndCancellation(t *testing.T) {
	s, q := portFixture(t)
	tt := ui.NewTester(s.View, 1280, 760)
	click(t, tt, "网络与连接")
	if got := s.filteredEntries(); len(got) != 1 || got[0].ID != tool.PortsToolID {
		t.Fatal("ports must have one catalog entry")
	}
	click(t, tt, "启动 端口检测")
	s.ports.target = "127.0.0.1"
	s.ports.ports = "80,81"
	tt.Frame()
	click(t, tt, "开始检测")
	settlePorts(t, s, tt, q)
	if s.ports.stats.Counts[portscan.Refused] != 2 || s.ports.result == nil {
		t.Fatal("scan results missing")
	}
	s.ports.filter = 1
	s.filterPorts()
	settlePorts(t, s, tt, q)
	if len(s.ports.index) != 2 {
		t.Fatal("all filter missing refused endpoints")
	}
	click(t, tt, "本机端口")
	settlePorts(t, s, tt, q)
	click(t, tt, "刷新一次")
	settlePorts(t, s, tt, q)
	if len(s.ports.localRows) != 2 {
		t.Fatal("listeners missing")
	}
	s.ports.listenTarget = "0.0.0.0:8080"
	tt.Frame()
	click(t, tt, "按地址查看连接")
	settlePorts(t, s, tt, q)
	if len(s.ports.localRows) != 1 || s.ports.localRows[0].PID != 1234 {
		t.Fatal("local owner attribution wrong")
	}
	click(t, tt, "自动刷新")
	click(t, tt, "停止刷新")
	settlePorts(t, s, tt, q)
	if s.ports.monitor {
		t.Fatal("stopped monitor restarted")
	}
	click(t, tt, "目标检测")
	settlePorts(t, s, tt, q)
	s.d.Ports.Engine.Dialer = portDialFunc(func(ctx context.Context, _, _ string) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() })
	s.ports.ports = "1-20"
	s.ports.concurrency = "2"
	tt.Frame()
	click(t, tt, "开始检测")
	click(t, tt, "停止检测")
	settlePorts(t, s, tt, q)
	if s.ports.stats.Completed >= s.ports.stats.Total || !strings.Contains(s.ports.status, "取消") {
		t.Fatal("cancellation shown as completed")
	}
}

func TestSingleHostModeNeverExpandsToSubnet(t *testing.T) {
	s, _ := portFixture(t)
	for _, target := range []string{"192.168.1", "192.168.1.0/24", "::1"} {
		s.ports.target = target
		if _, err := s.portOptions(); err == nil {
			t.Fatalf("single-host mode accepted a non-IPv4-host target %q", target)
		}
	}
	s.ports.mode = 1
	s.ports.target = "192.168.1"
	o, err := s.portOptions()
	if err != nil {
		t.Fatal(err)
	}
	p, err := portscan.Build(o)
	if err != nil || p.Hosts() != 254 {
		t.Fatal("network mode lost three-part compatibility")
	}
}
func TestPortLateResultsCannotRestartMonitor(t *testing.T) {
	s, q := portFixture(t)
	s.page = "ports"
	s.ports.view = 1
	started, release := make(chan struct{}), make(chan struct{})
	s.d.Ports.Local = localSourceFunc(func(context.Context) (netstate.Snapshot, error) {
		close(started)
		<-release
		return syntheticTCP(), nil
	})
	tt := ui.NewTester(s.View, 1280, 760)
	s.refreshPorts(true)
	<-started
	s.stopPorts()
	close(release)
	settlePorts(t, s, tt, q)
	if s.ports.monitor || !s.ports.snapshot.At.IsZero() {
		t.Fatal("cancelled first refresh published late data")
	}
	s.ports.target = "127.0.0.1"
	s.ports.view = 0
	s.ports.ports = "80"
	s.startPorts()
	s.showCollection("all")
	settlePorts(t, s, tt, q)
	for {
		select {
		case fn := <-q:
			fn()
		default:
			if s.page != "tools" || s.ports.running {
				t.Fatal("old work changed page")
			}
			return
		}
	}
}

func TestPortFilterMergesResultsArrivingAfterSnapshot(t *testing.T) {
	s, q := portFixture(t)
	s.page = "ports"
	o := portscan.DefaultOptions()
	o.Target = "127.0.0.1"
	o.Ports = "80,81,82"
	p, _ := portscan.Build(o)
	s.ports.result = &portscan.Result{Plan: p, Outcomes: make([]portscan.Outcome, 3)}
	step := make(chan struct{})
	s.portWork("检测中", func(ctx context.Context, emit func(portMessage)) (portOutcome, error) {
		emit(portMessage{update: portscan.Update{Stats: portscan.Stats{Total: 3, Started: 1, Completed: 1}, Changes: []portscan.Change{{Index: 0, Outcome: portscan.Outcome{State: portscan.Refused}}}}})
		select {
		case <-step:
		case <-ctx.Done():
			return portOutcome{}, ctx.Err()
		}
		emit(portMessage{update: portscan.Update{Stats: portscan.Stats{Total: 3, Started: 2, Completed: 2}, Changes: []portscan.Change{{Index: 1, Outcome: portscan.Outcome{State: portscan.Refused}}}}})
		<-ctx.Done()
		return portOutcome{}, ctx.Err()
	}, func(portOutcome, error) {})
	(<-q)()
	s.ports.filter = 1
	s.ports.query = "拒绝"
	s.filterPorts()
	filterResult := <-q
	close(step)
	(<-q)() // apply the new endpoint before the older filter snapshot
	filterResult()
	if len(s.ports.index) != 2 || s.ports.index[0] != 0 || s.ports.index[1] != 1 {
		t.Fatalf("filter lost streamed results: %v", s.ports.index)
	}
}
func TestPreviewPorts(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		for _, size := range []struct{ w, h int }{{1280, 760}, {1100, 680}} {
			for _, mode := range []string{"empty", "results", "network", "local", "detail", "advanced", "network-advanced"} {
				t.Run(fmt.Sprintf("%s/%dx%d/%s", theme, size.w, size.h, mode), func(t *testing.T) {
					s, _ := portFixture(t)
					s.page, s.prefs.Theme = "ports", theme
					a := &s.ports
					if mode == "results" {
						o := portscan.DefaultOptions()
						o.Target = "192.0.2.10"
						a.target = o.Target
						plan, _ := portscan.Build(o)
						a.result = &portscan.Result{Plan: plan, Outcomes: []portscan.Outcome{{State: portscan.Open, Micros: 1200}, {State: portscan.Refused}, {State: portscan.TimedOut}}}
						a.stats = portscan.Stats{Total: 3, Started: 3, Completed: 3}
						a.stats.Counts[portscan.Open] = 1
						a.stats.Counts[portscan.Refused] = 1
						a.stats.Counts[portscan.TimedOut] = 1
						a.index = []int{0}
						a.status = "检测完成 · 示例数据"
					}
					if mode == "local" || mode == "detail" {
						a.view = 1
						a.snapshot = syntheticTCP()
						a.localRows = netstate.Listeners(a.snapshot)
						a.status = "本机快照 · 示例数据"
						if mode == "detail" {
							a.detail = true
							a.listenTarget = "0.0.0.0:8080"
							a.localRows = netstate.Connections(a.snapshot, netip.MustParseAddrPort(a.listenTarget), 0, false, false)
						}
					}
					if mode == "network" || mode == "network-advanced" {
						a.mode = 1
						a.target = "192.0.2.0/24"
					}
					if mode == "advanced" || mode == "network-advanced" {
						a.advanced = true
					}
					tt := ui.NewTester(s.View, size.w, size.h)
					tt.Frame()
					for _, node := range tt.AccessAll() {
						if node.Role != ui.RoleButton {
							continue
						}
						b := node.Bounds
						if b.X < 0 || b.Y < 0 || b.W <= 0 || b.H <= 0 || b.X+b.W > float32(size.w)+1 || b.Y+b.H > float32(size.h)+1 {
							t.Errorf("offscreen button %s: %+v", node.Name, b)
						}
					}
					if out := os.Getenv("STOOLS_PREVIEW_DIR"); out != "" {
						suffix := ""
						if size.w < 1280 {
							suffix = "-compact"
						}
						f, err := os.Create(filepath.Join(out, "ports-"+mode+"-"+theme+suffix+".png"))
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
