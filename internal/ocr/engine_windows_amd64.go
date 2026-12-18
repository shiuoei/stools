package ocr

import (
	"github.com/shiuoei/stools/internal/ortcpu"
	"go.yaml.in/yaml/v3"
	xdraw "golang.org/x/image/draw"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type engine struct {
	det, rec *ortcpu.Session
	dict     []string
}

func load(dir, mode string) (*engine, error) {
	var cfg struct {
		Post struct {
			Dict []string `yaml:"character_dict"`
		} `yaml:"PostProcess"`
	}
	data, err := os.ReadFile(filepath.Join(dir, mode+"_rec.yml"))
	if err != nil || yaml.Unmarshal(data, &cfg) != nil {
		return nil, invalid
	}
	dict := append([]string{""}, cfg.Post.Dict...)
	dict = append(dict, " ")
	if mode == "small" && len(dict) != 18710 || mode == "tiny" && len(dict) != 6906 {
		return nil, invalid
	}
	open := func(kind string) (*ortcpu.Session, error) {
		return ortcpu.Open(filepath.Join(dir, "onnxruntime.dll"), filepath.Join(dir, mode+"_"+kind+".onnx"))
	}
	det, err := open("det")
	if err != nil {
		return nil, err
	}
	rec, err := open("rec")
	if err != nil {
		det.Close()
		return nil, err
	}
	return &engine{det, rec, dict}, nil
}
func (e *engine) close() { e.det.Close(); e.rec.Close() }

// Both Paddle models use planar BGR, with different normalization.
func tensor(src image.Image, r image.Rectangle, w, h int, detect bool) []float32 {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, r, draw.Over, nil)
	n := w * h
	out := make([]float32, n*3)
	for c := range 3 {
		mean, std := float32(.5), float32(.5)
		if detect {
			mean = []float32{.485, .456, .406}[c]
			std = []float32{.229, .224, .225}[c]
		}
		for i := range n {
			out[c*n+i] = (float32(dst.Pix[4*i+2-c])/255 - mean) / std
		}
	}
	return out
}

// Find horizontal text regions in the DB probability map. Keep the score
// threshold separate from the lower threshold used to connect strokes.
func boxes(prob []float32, w, h int, b image.Rectangle) []image.Rectangle {
	var out []image.Rectangle
	var queue []int
	for i, v := range prob {
		if v < .2 {
			continue
		}
		queue = append(queue[:0], i)
		prob[i] = 0
		sum := v
		r := image.Rect(i%w, i/w, i%w+1, i/w+1)
		for k := 0; k < len(queue); k++ {
			j := queue[k]
			x, y := j%w, j/w
			r = r.Union(image.Rect(x, y, x+1, y+1))
			for yy := max(0, y-1); yy <= min(h-1, y+1); yy++ {
				for xx := max(0, x-1); xx <= min(w-1, x+1); xx++ {
					z := yy*w + xx
					if prob[z] >= .2 {
						sum += prob[z]
						prob[z] = 0
						queue = append(queue, z)
					}
				}
			}
		}
		if min(r.Dx(), r.Dy()) < 3 || sum < float32(len(queue))*.45 {
			continue
		}
		pad := int(math.Round(.7 * float64(r.Dx()*r.Dy()) / float64(r.Dx()+r.Dy())))
		r = r.Inset(-pad)
		r = image.Rect(r.Min.X*b.Dx()/w, r.Min.Y*b.Dy()/h, (r.Max.X*b.Dx()+w-1)/w, (r.Max.Y*b.Dy()+h-1)/h).Add(b.Min).Intersect(b)
		if !r.Empty() {
			out = append(out, r)
		}
		if len(out) > 512 {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Min.Y < out[j].Min.Y })
	for i := 0; i < len(out); {
		j := i + 1
		for j < len(out) && out[j].Min.Y-out[i].Min.Y < out[i].Dy()/2 {
			j++
		}
		row := out[i:j]
		sort.Slice(row, func(a, b int) bool { return row[a].Min.X < row[b].Min.X })
		i = j
	}
	return out
}

func decode(y []float32, dict []string) (string, []float32) {
	steps := len(y) / len(dict)
	var centers []float32
	var s strings.Builder
	last := 0
	var score float32
	count := 0
	for len(y) >= len(dict) {
		best := 0
		for i, v := range y[:len(dict)] {
			if v > y[best] {
				best = i
			}
		}
		if best != 0 && best != last {
			s.WriteString(dict[best])
			for range dict[best] {
				centers = append(centers, (float32(steps-len(y)/len(dict))+.5)/float32(steps))
			}
			score += y[best]
			count++
		}
		last = best
		y = y[len(dict):]
	}
	if score < float32(count)*.5 {
		return "", nil
	}
	text := strings.TrimSpace(s.String())
	if len([]rune(text)) != len(centers) {
		return text, nil
	}
	cuts := make([]float32, len(centers)+1)
	for i := 1; i < len(centers); i++ {
		cuts[i] = (centers[i-1] + centers[i]) / 2
	}
	cuts[len(centers)] = 1
	return text, cuts
}
func (e *engine) recognize(img image.Image) ([]Line, error) {
	b := img.Bounds()
	scale := min(2., 1280/float64(max(b.Dx(), b.Dy())))
	dim := func(n int) int { return max(32, int(math.Round(float64(n)*scale/32))*32) }
	w, h := dim(b.Dx()), dim(b.Dy())
	prob, err := e.det.Run("x", "fetch_name_0", tensor(img, b, w, h, true), []int64{1, 3, int64(h), int64(w)}, []int64{1, 1, int64(h), int64(w)})
	if err != nil {
		return nil, err
	}
	regions := boxes(prob, w, h, b)
	if len(regions) > 512 {
		return nil, invalid
	}
	var lines []Line
	for _, r := range regions {
		width := min(2048, max(32, ((48*r.Dx()/r.Dy()+15)/16)*16))
		y, err := e.rec.Run("x", "fetch_name_0", tensor(img, r, width, 48, false), []int64{1, 3, 48, int64(width)}, []int64{1, int64(width / 8), int64(len(e.dict))})
		if err != nil {
			return nil, err
		}
		if text, cuts := decode(y, e.dict); text != "" {
			lines = append(lines, Line{r, text, cuts})
		}
	}
	return lines, nil
}
