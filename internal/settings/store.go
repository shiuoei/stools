// Package settings stores versioned preferences using replace-on-success writes.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shiuoei/stools/internal/tool"
)

type Preferences struct {
	Version   int                `json:"version"`
	Theme     string             `json:"theme"`
	Capture   CapturePreferences `json:"capture"`
	Ports     PortPreferences    `json:"ports"`
	Window    WindowPreferences  `json:"window"`
	Favorites []string           `json:"favorites,omitempty"`
}

// Clone isolates slices before preferences cross a worker/queue boundary.
func (p Preferences) Clone() Preferences {
	p.Favorites = slices.Clone(p.Favorites)
	return p
}

func Default() Preferences {
	return Preferences{Version: 1, Theme: "system", Capture: DefaultCapture(), Ports: DefaultPorts(), Window: WindowPreferences{CloseAction: "tray"}}
}

func (p Preferences) Validate() error {
	if err := p.Window.Validate(); err != nil {
		return err
	}
	if err := p.Ports.Validate(); err != nil {
		return err
	}
	if p.Version != 1 {
		return fmt.Errorf("不支持的设置版本 %d", p.Version)
	}
	if len(p.Favorites) > 512 {
		return errors.New("收藏工具过多")
	}
	seen := make(map[string]bool, len(p.Favorites))
	for _, id := range p.Favorites {
		if id == "" || len(id) > 100 || strings.ContainsAny(id, "\x00\r\n\t ") || seen[id] {
			return errors.New("收藏工具标识无效")
		}
		seen[id] = true
	}
	switch p.Theme {
	case "system", "light", "dark":
		return p.Capture.Validate()
	default:
		return fmt.Errorf("未知主题 %q", p.Theme)
	}
}

type Store struct{ Path string }

func (s Store) Load() (Preferences, error) {
	f, err := os.Open(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), err
	}
	defer f.Close()
	p := Default()
	// Existing installations retain close-to-exit when the new field is absent.
	p.Window.CloseAction = "exit"
	d := json.NewDecoder(io.LimitReader(f, 64<<10))
	if err := d.Decode(&p); err != nil {
		return Default(), fmt.Errorf("读取设置失败：%w", err)
	}
	if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
		return Default(), errors.New("设置文件包含多余内容")
	}
	if err := p.Validate(); err != nil {
		return Default(), err
	}
	p.Favorites = tool.CanonicalIDs(p.Favorites)
	return p, nil
}

func (s Store) Save(p Preferences) error {
	if err := p.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.Path)
}
