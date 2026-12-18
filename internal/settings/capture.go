package settings

import (
	"encoding/json"
	"errors"
	"strings"
)

// CapturePreferences is comparable so preferences can be checked as a value.
// Bindings is JSON text for configurable editor bindings, not user content.
type CapturePreferences struct {
	GlobalShortcut string `json:"globalShortcut"`
	Filename       string `json:"filename"`
	UploadPort     int    `json:"uploadPort"`
	UploadBed      string `json:"uploadBed"`
	UploadClose    bool   `json:"uploadClose"`
	OCREngine      int    `json:"ocrEngine"` // 0 automatic, 1 small, 2 tiny, 3 Tesseract
	OCRExecutable  string `json:"ocrExecutable"`
	OCRLanguage    string `json:"ocrLanguage"`
	AutoCenter     bool   `json:"autoCenter"`
	Border         bool   `json:"border"`
	HiddenTools    string `json:"hiddenTools"`
	Bindings       string `json:"bindings"`
}

func DefaultCapture() CapturePreferences {
	return CapturePreferences{GlobalShortcut: "CmdOrCtrl+Shift+A", Filename: "STools-{Y}{M}{D}-{H}{m}{s}-{ms}", UploadPort: 4126, OCRLanguage: "eng", AutoCenter: true}
}

func (p CapturePreferences) Validate() error {
	if p.OCREngine < 0 || p.OCREngine > 3 {
		return errors.New("无效的文字识别模式")
	}
	if p.UploadPort < 1 || p.UploadPort > 65535 {
		return errors.New("图床端口应在 1–65535 之间")
	}
	if len(p.GlobalShortcut) > 100 || len(p.OCRExecutable) > 1024 || len(p.OCRLanguage) > 100 || len(p.UploadBed) > 200 || len(p.Filename) > 180 || len(p.HiddenTools) > 500 || len(p.Bindings) > 8000 {
		return errors.New("截图设置内容过长")
	}
	if p.Bindings != "" {
		var bindings map[string]string
		if err := json.Unmarshal([]byte(p.Bindings), &bindings); err != nil {
			return errors.New("快捷键配置无效")
		}
	}
	for _, v := range []string{p.GlobalShortcut, p.OCRLanguage, p.Filename} {
		if strings.ContainsAny(v, "\x00\r\n") {
			return errors.New("截图设置包含无效字符")
		}
	}
	return nil
}
