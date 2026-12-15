package cutoutproc

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/shiuoei/stools/internal/tool/cutout"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sys/windows"
)

func digest(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func fixture(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func score(mask *image.Gray, truth image.Image) (float64, float64) {
	intersect, union, diff := 0, 0, 0
	for y := range mask.Rect.Dy() {
		for x := range mask.Rect.Dx() {
			p := int(mask.GrayAt(x, y).Y)
			q := int(color.GrayModel.Convert(truth.At(x, y)).(color.Gray).Y)
			if p >= 128 && q >= 128 {
				intersect++
			}
			if p >= 128 || q >= 128 {
				union++
			}
			diff += max(p-q, q-p)
		}
	}
	return float64(intersect) / float64(max(1, union)), float64(diff) / float64(255*len(mask.Pix))
}

// Explicit opt-in. Only use the pinned public benchmark, never user images.
func TestCutoutProducts(t *testing.T) { evaluate(t, "products", 120) }
func TestCutoutPortrait(t *testing.T) { evaluate(t, "portrait", 30) }

var models = map[cutout.Model]string{
	cutout.ISNet:  "60920e99c45464f2ba57bee2ad08c919a52bbf852739e96947fbb4358c0d964a",
	cutout.U2NetP: "309c8469258dda742793dce0ebea8e6dd393174f89934733ecc8b14c76f4ddd8",
	cutout.U2Net:  "8d10d2f3bb75ae3b6d527c77944fc5e7dcd94b29809d47a739a7a728a912b491",
}

func checkFiles(t *testing.T, dir string, model cutout.Model) {
	t.Helper()
	if digest(t, filepath.Join(dir, "onnxruntime.dll")) != "dec964ab1ee36cc9b0ae247d13b376627992fc57dec0454354017ab8fd84f1ea" || digest(t, filepath.Join(dir, "model.onnx")) != models[model] {
		t.Fatal("component digest mismatch")
	}
}

func evaluate(t *testing.T, dataset string, count int) {
	root := os.Getenv("STOOLS_CUTOUT_BENCH")
	if root == "" {
		t.Skip("run via cutout benchmark script")
	}
	ctx := t.Context()
	data := filepath.Join(root, "_cache", "cutout", dataset)
	for _, model := range []cutout.Model{cutout.ISNet, cutout.U2NetP, cutout.U2Net} {
		t.Run(string(model), func(t *testing.T) {
			dir := filepath.Join(root, "_helpers", "cutout-"+string(model))
			checkFiles(t, dir, model)
			var elapsed []time.Duration
			var total, mae float64
			var good int
			var peak uint64
			for i := range count {
				raw := fixture(t, filepath.Join(data, fmt.Sprintf("%03d.img", i)))
				truth := fixture(t, filepath.Join(data, fmt.Sprintf("%03d.png", i)))
				if raw.Bounds() != truth.Bounds() {
					t.Fatal("mask mismatch")
				}
				started := time.Now()
				src := image.NewNRGBA(raw.Bounds())
				draw.Draw(src, src.Bounds(), raw, image.Point{}, draw.Src)
				input, err := cutout.Input(ctx, src, model)
				if err != nil {
					t.Fatal(err)
				}
				pred, mem, err := Run(ctx, dir, model, uint64(i+1), input)
				if err != nil {
					t.Fatal(err)
				}
				peak = max(peak, mem)
				mask, err := cutout.Mask(ctx, model, pred, src.Rect.Size())
				if err != nil {
					t.Fatal(err)
				}
				result, err := cutout.Composite(ctx, src, mask, nil)
				if err != nil {
					t.Fatal(err)
				}
				elapsed = append(elapsed, time.Since(started))
				iou, diff := score(mask, truth)
				total += iou
				mae += diff
				if iou >= 0.9 {
					good++
				}
				if i < 4 && dataset == "products" {
					name := filepath.Join(root, "previews", "cutout", fmt.Sprintf("%s-%d.png", model, i))
					if err = os.MkdirAll(filepath.Dir(name), 0700); err != nil {
						t.Fatal(err)
					}
					f, err := os.Create(name)
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(f, result)
					if e := f.Close(); err != nil || e != nil {
						t.Fatal("preview failed")
					}
				}
				if (i+1)%30 == 0 {
					times := slices.Clone(elapsed)
					slices.Sort(times)
					n := len(times)
					t.Logf("n=%d IoU=%.4f MAE=%.4f IoU>=.90=%d p50=%s p95=%s peakWorkerCommit=%.1f MiB", n, total/float64(n), mae/float64(n), good, times[(n-1)/2].Round(time.Millisecond), times[(n*95+99)/100-1].Round(time.Millisecond), float64(peak)/(1<<20))
				}
			}
		})
	}
}

// Measure a fixed, decoded 12 MP image. Each run includes rehashing, cold
// session creation, process teardown, full resolution alpha and a preview.
func TestCutout12MP(t *testing.T) {
	root := os.Getenv("STOOLS_CUTOUT_BENCH")
	if root == "" {
		t.Skip("run via cutout benchmark script")
	}
	ctx := t.Context()
	const model = cutout.U2NetP
	dir := filepath.Join(root, "_helpers", "cutout-"+string(model))
	raw := fixture(t, filepath.Join(root, "_cache", "cutout", "products", "000.img"))
	src := image.NewNRGBA(image.Rect(0, 0, 4000, 3000))
	xdraw.ApproxBiLinear.Scale(src, src.Bounds(), raw, raw.Bounds(), draw.Src, nil)
	preview := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	var times []time.Duration
	var peak uint64
	for i := range 30 {
		start := time.Now()
		checkFiles(t, dir, model)
		input, err := cutout.Input(ctx, src, model)
		if err != nil {
			t.Fatal(err)
		}
		pred, mem, err := Run(ctx, dir, model, uint64(i+1), input)
		if err != nil {
			t.Fatal(err)
		}
		peak = max(peak, mem)
		mask, err := cutout.Mask(ctx, model, pred, src.Rect.Size())
		if err != nil {
			t.Fatal(err)
		}
		result, err := cutout.Composite(ctx, src, mask, nil)
		if err != nil {
			t.Fatal(err)
		}
		xdraw.ApproxBiLinear.Scale(preview, preview.Bounds(), result, result.Bounds(), draw.Src, nil)
		times = append(times, time.Since(start))
	}
	// Windows PROCESS_MEMORY_COUNTERS on amd64. PeakPagefileUsage tracks
	// peak commit. Sum of independent peaks is a conservative upper bound.
	var counters [9]uint64
	fn := windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")
	ok, _, err := fn.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&counters[0])), unsafe.Sizeof(counters))
	if ok == 0 {
		t.Fatal(err)
	}
	t.Logf("12MP first=%s peakParentCommit=%.1f MiB peakWorkerCommit=%.1f MiB", times[0].Round(time.Millisecond), float64(counters[8])/(1<<20), float64(peak)/(1<<20))
	slices.Sort(times)
	t.Logf("12MP n=30 p50=%s p95=%s", times[14].Round(time.Millisecond), times[28].Round(time.Millisecond))
}
