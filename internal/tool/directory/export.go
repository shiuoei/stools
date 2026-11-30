package directory

import (
	"context"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type ExportOptions struct{ IncludeExt, ExcelSafe bool }

// Export writes an explicitly chosen file. O_EXCL never silently replaces
// existing data; unsuccessful writes clean up only this operation's own file.
func Export(ctx context.Context, p *Plan, path string, options ExportOptions) (count int, err error) {
	if p == nil || p.clear {
		return 0, errors.New("请先生成文件分组预览")
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return 0, errors.New("文件已存在，请选择其他文件名")
		}
		return 0, err
	}
	owned, statErr := f.Stat()
	if statErr != nil {
		f.Close()
		return 0, statErr
	}
	complete := false
	defer func() {
		_ = f.Close()
		if !complete {
			if st, e := os.Lstat(path); e == nil && os.SameFile(st, owned) {
				_ = os.Remove(path)
			}
		}
	}()
	if _, err := f.WriteString("\ufeff"); err != nil {
		return 0, err
	}
	w := csv.NewWriter(f)
	w.UseCRLF = true
	if err := w.Write([]string{"文件名"}); err != nil {
		return 0, err
	}
	for _, it := range p.items {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if !it.info.Mode().IsRegular() || isLink(it.info) || samePath(filepath.Join(p.dir, it.row.Name), path) {
			continue
		}
		name := filepath.Base(it.row.Name)
		if !options.IncludeExt {
			name = WithoutExtension(name)
		}
		trimmed := strings.TrimLeft(name, " \t\r\n")
		if options.ExcelSafe && len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
			name = "'" + name
		}
		if err := w.Write([]string{name}); err != nil {
			return 0, err
		}
		count++
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	if err := f.Close(); err != nil {
		return 0, err
	}
	complete = true
	return count, nil
}
