package portscan

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"
)

// WriteReport streams a frozen run and its selected indices, never live form values.
func WriteReport(ctx context.Context, w io.Writer, r *Result, indices []int, csvFormat bool) error {
	o := r.Plan.Options()
	terminal := "已完成"
	if r.Err != nil {
		terminal = "部分结果"
	}
	meta := []string{terminal, o.Target, o.Ports, fmt.Sprintf("超时 %dms / 并发 %d / 速率 %d 次每秒", o.Timeout.Milliseconds(), o.Concurrency, o.Rate), r.Started.Format(time.RFC3339), r.Ended.Format(time.RFC3339), fmt.Sprintf("已完成 %d/%d；未启动 %d", r.Stats.Completed, r.Stats.Total, r.Stats.Total-r.Stats.Started)}
	if csvFormat {
		if _, err := io.WriteString(w, "\ufeff"); err != nil {
			return err
		}
		cw := csv.NewWriter(w)
		cw.UseCRLF = true
		if err := cw.Write(append([]string{"任务"}, meta...)); err != nil {
			return err
		}
		if err := cw.Write([]string{"IP", "端口", "状态", "连接耗时(ms)"}); err != nil {
			return err
		}
		for _, i := range indices {
			if err := ctx.Err(); err != nil {
				return err
			}
			ep := r.Plan.Endpoint(i)
			v := r.Outcomes[i]
			elapsed := ""
			if v.State == Open {
				elapsed = strconv.FormatFloat(float64(v.Micros)/1000, 'f', 2, 64)
			}
			if err := cw.Write([]string{ep.Addr().String(), strconv.Itoa(int(ep.Port())), v.State.String(), elapsed}); err != nil {
				return err
			}
		}
		cw.Flush()
		return cw.Error()
	}
	if _, err := fmt.Fprintf(w, "端口检测报告 · %s\r\n目标：%s\r\n端口：%s\r\n%s\r\n开始：%s\r\n结束：%s\r\n%s\r\n", meta[0], meta[1], meta[2], meta[3], meta[4], meta[5], meta[6]); err != nil {
		return err
	}
	for s := Open; s <= Cancelled; s++ {
		if _, err := fmt.Fprintf(w, "%s：%d  ", s, r.Stats.Counts[s]); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprint(w, "\r\n\r\n"); err != nil {
		return err
	}
	for _, i := range indices {
		if err := ctx.Err(); err != nil {
			return err
		}
		v := r.Outcomes[i]
		if _, err := fmt.Fprintf(w, "%s\t%s\r\n", r.Plan.Endpoint(i), v.State); err != nil {
			return err
		}
	}
	return nil
}

// Export exclusively creates the chosen file; failure cleans up only that file.
func Export(ctx context.Context, path string, r *Result, indices []int, csvFormat bool) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		if err != nil {
			os.Remove(path)
		}
	}()
	if err = WriteReport(ctx, f, r, indices, csvFormat); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return f.Close()
}
