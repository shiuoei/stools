// Package customs owns identifier plans and the browser-assisted download state machine.
package customs

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/shiuoei/stools/internal/tabular"
)

const DefaultURL = "https://swapp.singlewindow.cn/decserver/sw/dec/printCluster/entries/ftl/1/0/0/{id}.pdf"
const MaxItems = 10000

type Options struct {
	URL          string `json:"url"`
	Directory    string `json:"directory"`
	Keyboard     bool   `json:"keyboard"`
	SkipExisting bool   `json:"skipExisting"`
	Dedupe       bool   `json:"dedupe"`
	Strict       bool   `json:"strict"`
	IntervalMS   int    `json:"intervalMs"`
	TimeoutMS    int    `json:"timeoutMs"`
}

func DefaultOptions() Options {
	return Options{URL: DefaultURL, SkipExisting: true, Dedupe: true, Strict: true, IntervalMS: 4000, TimeoutMS: 60000}
}

type Item struct {
	Key, ID string
	Rows    []int
}
type Rejected struct {
	Row           int
	Value, Reason string
}
type Plan struct {
	Source, SourceHash, Sheet, Hash string
	Column                          string
	Skip                            int
	Options                         Options
	Items                           []Item
	Rejected                        []Rejected
	Empty, Duplicates               int
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var strictIdentifier = regexp.MustCompile(`^[A-Za-z0-9]{18}$`)
var reservedName = regexp.MustCompile(`^(COM|LPT)[1-9]$`)

func (o Options) Validate() error {
	if len(o.URL) > 4096 || strings.Count(o.URL, "{id}") != 1 {
		return errors.New("URL 模板须包含且只包含一个 {id}")
	}
	u, e := url.Parse(strings.Replace(o.URL, "{id}", "STOOLS_ID", 1))
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || strings.Contains(u.RawQuery, "STOOLS_ID") || !strings.Contains(u.Path, "STOOLS_ID") {
		return errors.New("URL 须为 HTTPS，编号占位符须在路径中，不含账号或片段")
	}
	if o.IntervalMS < 1000 || o.IntervalMS > 60000 || o.TimeoutMS < 15000 || o.TimeoutMS > 300000 {
		return errors.New("间隔应为 1000–60000 ms，等待上限应为 15000–300000 ms")
	}
	return nil
}
func Build(d tabular.Data, o Options) (*Plan, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	p := &Plan{Source: d.File, SourceHash: d.Hash, Sheet: d.Sheet, Column: d.Column, Skip: d.Skip, Options: o}
	seen := make(map[string]int)
	names := make(map[string]string)
	conflicts := make(map[string]bool)
	for _, c := range d.Cells {
		id := strings.TrimSpace(c.Value)
		if id == "" {
			p.Empty++
			continue
		}
		if len(id) > 256 {
			p.Rejected = append(p.Rejected, Rejected{Row: c.Row, Value: "（内容过长，未载入）", Reason: "编号内容超过允许长度，请核对原表"})
			continue
		}
		id = strings.Clone(id)
		reason := c.Issue
		if reason == "" && !identifier.MatchString(id) {
			reason = "编号只能包含字母、数字、下划线或连字符，最长 64 位"
		}
		if reason == "" && o.Strict && !strictIdentifier.MatchString(id) {
			reason = "当前模板要求 18 位字母数字文本"
		}
		base := strings.ToUpper(strings.SplitN(id, ".", 2)[0])
		if reason == "" && (base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || reservedName.MatchString(base)) {
			reason = "编号与 Windows 保留文件名冲突"
		}
		if prior, ok := names[strings.ToLower(id)]; ok && prior != id {
			reason = "编号大小写不同但文件名冲突，请人工处理"
			conflicts[strings.ToLower(id)] = true
		}
		if reason != "" {
			p.Rejected = append(p.Rejected, Rejected{Row: c.Row, Value: id, Reason: reason})
			continue
		}
		if i, ok := seen[id]; ok && o.Dedupe {
			p.Items[i].Rows = append(p.Items[i].Rows, c.Row)
			p.Duplicates++
			continue
		}
		if len(p.Items) >= MaxItems {
			return nil, errors.New("有效编号超过 10000 项，请分批导入")
		}
		key := sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%d/%s", d.Hash, c.Row, len(p.Items), id)))
		seen[id] = len(p.Items)
		names[strings.ToLower(id)] = id
		p.Items = append(p.Items, Item{Key: hex.EncodeToString(key[:16]), ID: id, Rows: []int{c.Row}})
	}
	var accepted []Item
	for _, item := range p.Items {
		if conflicts[strings.ToLower(item.ID)] {
			for _, row := range item.Rows {
				p.Rejected = append(p.Rejected, Rejected{Row: row, Value: item.ID, Reason: "编号大小写不同但文件名冲突，请人工处理"})
			}
		} else {
			accepted = append(accepted, item)
		}
	}
	p.Items = accepted
	p.Hash = p.fingerprint()
	return p, nil
}

// Reconfigure creates a new plan for routing/execution preferences while retaining
// the frozen identifiers. A new destination or URL requires renewed file evidence.
func Reconfigure(s Snapshot, o Options) (Snapshot, error) {
	if err := o.Validate(); err != nil {
		return s, err
	}
	if err := s.Validate(); err != nil {
		return s, err
	}
	out := s.Clone()
	p := *s.Plan
	p.Options = o
	p.Hash = p.fingerprint()
	out.Plan = &p
	for i := range out.Records {
		r := &out.Records[i]
		if o.URL != s.Plan.Options.URL || (o.Directory != s.Plan.Options.Directory && (r.State == Verified || r.State == Existing)) {
			r.State = NeedsReview
			r.Note = "执行目标已变化，请重新核验本地文件"
		}
	}
	return out, nil
}
func (p *Plan) fingerprint() string {
	copyPlan := *p
	copyPlan.Hash = ""
	b, _ := json.Marshal(copyPlan)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (p *Plan) URL(i int) string {
	return strings.Replace(p.Options.URL, "{id}", url.PathEscape(p.Items[i].ID), 1)
}
func (p *Plan) Validate() error {
	if p == nil || len(p.Items) > MaxItems || len(p.Rejected) > tabular.MaxRows || p.Hash != p.fingerprint() {
		return errors.New("任务计划无效或内容已变化")
	}
	if err := p.Options.Validate(); err != nil {
		return err
	}
	seen := make(map[string]bool)
	for _, v := range p.Items {
		if !identifier.MatchString(v.ID) || v.Key == "" || seen[v.Key] || len(v.Rows) == 0 {
			return errors.New("任务编号或身份无效")
		}
		seen[v.Key] = true
	}
	return nil
}

type State string

const (
	Pending     State = "待处理"
	Submitted   State = "链接已提交"
	Waiting     State = "等待下载"
	Verified    State = "已下载"
	Existing    State = "已存在"
	Confirmed   State = "人工确认"
	NeedsReview State = "待确认"
	Failed      State = "失败"
	Skipped     State = "用户跳过"
)

func (s State) Terminal() bool {
	return s == Verified || s == Existing || s == Confirmed || s == Skipped
}

type Record struct {
	Key, ID        string
	State          State
	Attempts       int
	At, File, Note string
	Bytes          int64
	ElapsedMS      int64
}
type Snapshot struct {
	Version int
	Plan    *Plan
	Records []Record
	Started string
}

func NewSnapshot(p *Plan) Snapshot {
	r := Snapshot{Version: 1, Plan: p, Records: make([]Record, len(p.Items))}
	for i, v := range p.Items {
		r.Records[i] = Record{Key: v.Key, ID: v.ID, State: Pending}
	}
	return r
}
func (s Snapshot) Clone() Snapshot { s.Records = append([]Record(nil), s.Records...); return s }
func (s Snapshot) Validate() error {
	if s.Version != 1 {
		return errors.New("不支持的任务快照版本")
	}
	if err := s.Plan.Validate(); err != nil {
		return err
	}
	if len(s.Records) != len(s.Plan.Items) {
		return errors.New("快照记录与计划不一致")
	}
	for i, r := range s.Records {
		v := s.Plan.Items[i]
		if r.Key != v.Key || r.ID != v.ID || r.Attempts < 0 || r.Attempts > 10000 || r.ElapsedMS < 0 || r.ElapsedMS > 366*24*60*60*1000 || r.Bytes < 0 || len(r.Note) > 4096 || len(r.File) > 32768 {
			return errors.New("快照项目无效")
		}
		switch r.State {
		case Pending, Submitted, Waiting, Verified, Existing, Confirmed, NeedsReview, Failed, Skipped:
		default:
			return errors.New("快照状态无效")
		}
	}
	return nil
}
