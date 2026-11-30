package capture

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Upload preserves shortcut-capture's local image-bed protocol. Nothing is sent
// until the user invokes Upload, and only the configured loopback service is contacted.
func Upload(ctx context.Context, png []byte, port int, bed string) (string, error) {
	if port < 1 || port > 65535 {
		return "", errors.New("图床端口应在 1–65535 之间")
	}
	data := url.Values{"base64": {"data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}, "autoCopy": {"true"}}
	if bed != "" {
		data.Set("bed", bed)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port), strings.NewReader(data.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("无法连接本地图床，请确认服务已启动")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return "", fmt.Errorf("图床返回状态 %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil {
		return "", errors.New("无法读取图床响应")
	}
	if len(body) > 1<<20 {
		return "", errors.New("图床响应过大")
	}
	result := strings.TrimSpace(string(body))
	if result == "" {
		return "", errors.New("图床返回空响应")
	}
	return result, nil
}

type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.max {
		return 0, errors.New("OCR 输出过大")
	}
	return b.Buffer.Write(p)
}

// OCR uses a local Tesseract installation, replacing the upstream uTools plugin
// redirect. Image data goes over stdin, with no temporary image written to disk.
func OCR(ctx context.Context, png []byte, executable, language string) (string, error) {
	if executable == "" {
		executable = "tesseract"
	}
	if language == "" {
		language = "eng"
	}
	for _, r := range language {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '+') {
			return "", errors.New("OCR 语言代码无效")
		}
	}
	path, err := exec.LookPath(executable)
	if err != nil {
		return "", errors.New("未找到本地 Tesseract，请在截图设置中填写程序路径")
	}
	cmd := exec.CommandContext(ctx, path, "stdin", "stdout", "-l", language)
	configureCommand(cmd)
	cmd.Stdin = bytes.NewReader(png)
	out := &limitedBuffer{max: 1 << 20}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("OCR 识别失败，请检查程序及对应语言包")
	}
	result := strings.TrimSpace(out.String())
	if result == "" {
		return "", errors.New("没有识别到文字")
	}
	return result, nil
}
