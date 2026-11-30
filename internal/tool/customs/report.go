package customs

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/shiuoei/stools/internal/fileops"
)

func ReadSnapshot(ctx context.Context, file string) (Snapshot, error) {
	f, err := os.Open(file)
	if err != nil {
		return Snapshot{}, errors.New("无法打开任务快照")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16<<20+1))
	if err != nil || len(b) > 16<<20 {
		return Snapshot{}, errors.New("任务快照读取失败或超出 16 MiB")
	}
	if err = ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	var s Snapshot
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil {
		return s, errors.New("任务快照格式无效")
	}
	if d.Decode(new(any)) != io.EOF {
		return s, errors.New("任务快照含额外内容")
	}
	if err = s.Validate(); err != nil {
		return s, err
	}
	for i := range s.Records {
		r := &s.Records[i]
		if r.State == Submitted || r.State == Waiting || r.State == Verified || r.State == Existing {
			r.State = NeedsReview
			r.Note = "导入的记录需要重新核验本地文件"
		}
	}
	return s, nil
}

// Export is explicitly invoked, exclusively creates the target, and removes only
// its own incomplete output on error. Existing user files are never truncated.
func Export(ctx context.Context, path string, s Snapshot, checkpoint bool) (err error) {
	if err = s.Validate(); err != nil {
		return err
	}
	return fileops.WriteExclusive(ctx, path, func(w io.Writer) error {
		if checkpoint {
			enc := json.NewEncoder(w)
			enc.SetIndent("", "  ")
			return enc.Encode(s)
		}
		return WriteCSV(ctx, w, s)
	})
}
func WriteCSV(ctx context.Context, w io.Writer, s Snapshot) error {
	if _, err := io.WriteString(w, "\ufeff"); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	if err := cw.Write([]string{"序号", "唯一编号（Excel 文本保护）", "状态", "时间", "耗时秒", "备注", "来源行", "尝试次数", "文件"}); err != nil {
		return err
	}
	safe := func(v string) string {
		trimmed := strings.TrimLeft(v, " \t\r\n")
		if strings.HasPrefix(trimmed, "=") || strings.HasPrefix(trimmed, "+") || strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "@") || strings.HasPrefix(v, "\t") || strings.HasPrefix(v, "\r") {
			return "'" + v
		}
		return v
	}
	for i, r := range s.Records {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := r.ID
		digits := len(id) > 14
		for _, c := range id {
			if c < '0' || c > '9' {
				digits = false
				break
			}
		}
		if digits {
			id = "'" + id
		}
		if err := cw.Write([]string{strconv.Itoa(i + 1), safe(id), string(r.State), r.At, strconv.FormatFloat(float64(r.ElapsedMS)/1000, 'f', 1, 64), safe(r.Note), fmt.Sprint(s.Plan.Items[i].Rows), strconv.Itoa(r.Attempts), safe(r.File)}); err != nil {
			return err
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("报告写入失败：%w", err)
	}
	return nil
}
