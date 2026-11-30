package capture

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

func Decode(data []byte) (*Document, error) {
	if len(data) > MaxFileBytes {
		return nil, errors.New("图片文件不能超过 32 MiB")
	}
	info, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("无法读取图片，支持 PNG/JPEG/GIF/BMP/WebP")
	}
	if info.Width <= 0 || info.Height <= 0 || int64(info.Width)*int64(info.Height) > MaxPixels {
		return nil, errors.New("图片不能超过 2400 万像素")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("图片数据损坏")
	}
	return New(img)
}

func Open(path string) (*Document, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	return Decode(data)
}

func DecodeDataURL(input string) (*Document, error) {
	input = strings.TrimSpace(input)
	if len(input) > base64.StdEncoding.EncodedLen(MaxFileBytes)+1024 {
		return nil, errors.New("Base64 图片过大")
	}
	input, _, _ = strings.Cut(input, "#") // Original plugin optionally appended window coordinates.
	head, payload, ok := strings.Cut(input, ",")
	if !ok || !strings.HasPrefix(head, "data:image/") || !strings.HasSuffix(head, ";base64") {
		return nil, errors.New("请输入 data:image/…;base64, 开头的图片")
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, errors.New("Base64 图片编码无效")
	}
	return Decode(data)
}

func (s Snapshot) PNG(ctx context.Context) ([]byte, error) {
	img, err := s.Render(ctx)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Save writes to a sibling temporary file; failed encoding never truncates the destination.
func (s Snapshot) Save(ctx context.Context, path string) error {
	img, err := s.Render(ctx)
	if err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
		return errors.New("保存格式请选择 .png 或 .jpg")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".stools-image-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if ext == ".png" {
		err = png.Encode(f, img)
	} else {
		err = jpeg.Encode(f, img, &jpeg.Options{Quality: 95})
	}
	if err != nil {
		f.Close()
		return err
	}
	if err = ctx.Err(); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Filename expands the upstream naming tokens. It returns a basename, never a path.
func Filename(pattern string, now time.Time) (string, error) {
	if pattern == "" {
		pattern = "STools-{Y}{M}{D}-{H}{m}{s}-{ms}"
	}
	var random [5]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	values := map[string]string{"Y": now.Format("2006"), "M": now.Format("01"), "D": now.Format("02"), "H": now.Format("15"), "m": now.Format("04"), "s": now.Format("05"), "ms": fmt.Sprintf("%03d", now.Nanosecond()/1e6), "rand": hex.EncodeToString(random[:]), "since_millisecond": strconv.FormatInt(now.UnixMilli(), 10), "since_second": strconv.FormatInt(now.Unix(), 10)}
	for k, v := range values {
		pattern = strings.ReplaceAll(pattern, "{"+k+"}", v)
	}
	if len(pattern) > 180 || strings.TrimSpace(pattern) == "" || strings.ContainsAny(pattern, "/\\:*?\"<>|{}\x00\r\n") || strings.HasSuffix(pattern, ".") || strings.HasSuffix(pattern, " ") {
		return "", errors.New("文件名模板无效，请勿包含路径或未知变量")
	}
	upper := strings.ToUpper(strings.Split(pattern, ".")[0])
	if upper == "CON" || upper == "PRN" || upper == "AUX" || upper == "NUL" || (len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) && upper[3] >= '1' && upper[3] <= '9') {
		return "", errors.New("不能使用系统保留文件名")
	}
	return pattern + ".png", nil
}
