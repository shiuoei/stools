package settings

import (
	"bytes"
	"encoding/json"
	"errors"
)

type WindowPreferences struct {
	CloseAction string `json:"closeAction"`
	HideOnLogin bool   `json:"hideOnLogin"`
}

func (p *WindowPreferences) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("窗口设置不能为空")
	}
	type preferences WindowPreferences
	next := preferences{CloseAction: "exit"}
	if err := json.Unmarshal(data, &next); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for _, key := range []string{"closeAction", "hideOnLogin"} {
		if raw, ok := fields[key]; ok && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return errors.New("窗口设置字段不能为空")
		}
	}
	*p = WindowPreferences(next)
	return nil
}

func (p WindowPreferences) Validate() error {
	if p.CloseAction != "tray" && p.CloseAction != "exit" {
		return errors.New("未知的窗口关闭方式")
	}
	return nil
}
