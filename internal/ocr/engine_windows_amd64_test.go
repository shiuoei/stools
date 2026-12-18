package ocr

import (
	"context"
	"errors"
	"github.com/shiuoei/stools/internal/capture"
	"golang.org/x/sys/windows"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestLocateComponents(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "STools.exe")
	cache := filepath.Join(root, "cache")
	bundle := filepath.Join(root, "ocr")
	check := func(dir string, state ComponentState) {
		t.Helper()
		if got, actual := locate(cache, exe); got != dir || actual != state {
			t.Fatalf("unexpected location or state %v", actual)
		}
	}
	check("", Missing)
	for _, dir := range []string{bundle, cache} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if dir == bundle {
			check("", Damaged)
		} else {
			check(bundle, Bundled)
		}
		if err := os.WriteFile(filepath.Join(dir, files[0].name), nil, 0600); err != nil {
			t.Fatal(err)
		}
		if dir == bundle {
			check(bundle, Bundled)
		} else {
			check(cache, Installed)
		}
	}
}

func TestLocalModel(t *testing.T) {
	dir, mode := os.Getenv("STOOLS_OCR_TEST_DIR"), os.Getenv("STOOLS_OCR_TEST_MODE")
	if dir == "" {
		t.Skip("optional model benchmark")
	}
	start := time.Now()
	release, err := hold(dir, mode)
	if err != nil {
		t.Fatal("verification failed")
	}
	defer release()
	e, err := load(dir, mode)
	if err != nil {
		t.Fatal(err)
	}
	defer e.close()
	t.Log("verified load", time.Since(start))
	samples := []string{"截图识别测试", "订单编号202612180001", "请确认收货地址", "上海市浦东新区", "STools Windows 11", "移动选区调整大小", "商品数量12345", "文字识别支持中英文"}
	for _, n := range []int{1, 8, 24} {
		img := image.NewNRGBA(image.Rect(0, 0, 480, 20+36*n))
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		doc, _ := capture.New(img)
		for i := range n {
			doc.Add(capture.Mark{Kind: capture.Text, Text: samples[i%len(samples)], Size: float64(16 + i%4*2), Color: color.NRGBA{20, 20, 20, 255}, Points: []capture.Point{{X: 15, Y: float64(10 + i*36)}}})
		}
		img, _ = doc.Snapshot().Render(t.Context())
		var total time.Duration
		for j := range 6 {
			start = time.Now()
			lines, err := e.recognize(img)
			if err != nil {
				t.Fatal(err)
			}
			elapsed := time.Since(start)
			if j == 0 {
				matches := 0
				for i, line := range lines {
					if strings.ReplaceAll(line.Text, " ", "") == strings.ReplaceAll(samples[i%len(samples)], " ", "") {
						matches++
					}
				}
				t.Logf("rows=%d first=%v detected=%d exact=%d", n, elapsed, len(lines), matches)
				if len(lines) == 0 {
					t.Error("no detections")
				}
			} else {
				total += elapsed / 5
			}
		}
		t.Log("mean", total)
	}
	var info struct {
		Size, Faults  uint32
		Peak, Current uintptr
		More          [6]uintptr
	}
	info.Size = uint32(unsafe.Sizeof(info))
	windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo").Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&info)), uintptr(info.Size))
	t.Log("peak working set MiB", info.Peak>>20)
}
func TestMain(m *testing.M) { HandleWorker(); os.Exit(m.Run()) }
func TestInstalledWorker(t *testing.T) {
	if os.Getenv("STOOLS_OCR_INSTALL_TEST") != "1" {
		t.Skip("optional download and worker check")
	}
	if err := Install(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state := Inspect(t.Context()); state != Installed && state != Bundled {
		t.Fatalf("unexpected component state %v", state)
	}
	var c Client
	defer c.Close()
	img := image.NewNRGBA(image.Rect(0, 0, 360, 80))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	doc, _ := capture.New(img)
	const text = "本地识别测试123"
	doc.Add(capture.Mark{Kind: capture.Text, Text: text, Size: 24, Color: color.NRGBA{0, 0, 0, 255}, Points: []capture.Point{{X: 15, Y: 22}}})
	data, _ := doc.Snapshot().PNG(t.Context())
	for _, mode := range []string{"tiny", "small"} {
		start := time.Now()
		if _, err := c.Run(t.Context(), mode, nil); err != nil {
			t.Fatal(err)
		}
		t.Log(mode, "worker warmup", time.Since(start))
		p := c.current
		for range 2 {
			start = time.Now()
			lines, err := c.Run(t.Context(), mode, data)
			if err != nil || len(lines) != 1 || strings.ReplaceAll(lines[0].Text, " ", "") != text || p != c.current {
				t.Fatal("worker recognition or reuse failed", err)
			}
			t.Log("warm latency", time.Since(start))
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if _, err := c.Run(ctx, "small", data); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("deadline ignored")
	}
}

func TestInvalidModel(t *testing.T) {
	if _, err := hold(t.TempDir(), "invalid"); err == nil {
		t.Fatal("unknown mode")
	}
	if err := files[0].verify(strings.NewReader("wrong"), new(strings.Builder)); err == nil {
		t.Fatal("accepted wrong bytes")
	}
}
