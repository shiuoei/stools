// Package tabular reads a bounded identifier column without spreadsheet evaluation.
package tabular

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const MaxFile = 32 << 20
const MaxRows = 20000

type Options struct {
	Sheet, Column, Encoding string
	Skip                    int
}
type Cell struct {
	Row                int
	Value, Kind, Issue string
}
type Data struct {
	File, Hash, Sheet string
	Column            string
	Skip              int
	Sheets            []string
	Cells             []Cell
}

func Column(s string) (int, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if n, e := strconv.Atoi(s); e == nil && n >= 1 && n <= 16384 {
		return n, nil
	}
	n := 0
	for _, c := range s {
		if c < 'A' || c > 'Z' {
			return 0, errors.New("编号列应为 A–XFD 或 1–16384")
		}
		n = n*26 + int(c-'A'+1)
		if n > 16384 {
			return 0, errors.New("编号列超出范围")
		}
	}
	if n == 0 {
		return 0, errors.New("请选择编号列")
	}
	return n, nil
}
func Read(ctx context.Context, file string, o Options) (Data, error) {
	d := Data{File: file, Column: o.Column, Skip: o.Skip}
	if err := ctx.Err(); err != nil {
		return d, err
	}
	col, err := Column(o.Column)
	if err != nil {
		return d, err
	}
	if o.Skip < 0 || o.Skip > 10000 {
		return d, errors.New("跳过行数应为 0–10000")
	}
	f, err := os.Open(file)
	if err != nil {
		return d, errors.New("无法打开编号清单")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > MaxFile {
		return d, errors.New("清单须为不超过 32 MiB 的普通文件")
	}
	input, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil || len(input) > MaxFile {
		return d, errors.New("清单读取失败或超出大小限制")
	}
	if err = ctx.Err(); err != nil {
		return d, err
	}
	after, err := f.Stat()
	if err != nil || after.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) {
		return d, errors.New("清单在读取时发生变化，请重新导入")
	}
	h := sha256.Sum256(input)
	d.Hash = hex.EncodeToString(h[:])
	switch strings.ToLower(filepath.Ext(file)) {
	case ".csv":
		if o.Encoding == "GB18030" {
			input, err = simplifiedchinese.GB18030.NewDecoder().Bytes(input)
			if err != nil {
				return d, errors.New("CSV 编码无效")
			}
		} else if o.Encoding != "" && o.Encoding != "UTF-8" {
			return d, errors.New("不支持的 CSV 编码")
		}
		if !utf8.Valid(input) || bytes.Contains(input, []byte{0xef, 0xbf, 0xbd}) {
			return d, errors.New("CSV 含无效字符，请确认 UTF-8 / GB18030 编码")
		}
		d.Sheet, d.Sheets = "CSV", []string{"CSV"}
		r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(input, []byte{0xef, 0xbb, 0xbf})))
		r.FieldsPerRecord = -1
		for row := 1; ; row++ {
			if err = ctx.Err(); err != nil {
				return d, err
			}
			record, e := r.Read()
			if e == io.EOF {
				break
			}
			if e != nil {
				return d, fmt.Errorf("CSV 第 %d 条记录格式无效", row)
			}
			if row <= o.Skip {
				continue
			}
			if len(d.Cells) >= MaxRows {
				return d, errors.New("清单超过 20000 条记录，请分批导入")
			}
			if col <= len(record) {
				d.Cells = append(d.Cells, Cell{Row: row, Value: record[col-1], Kind: "text"})
			}
		}
	case ".xlsx":
		err = readXLSX(ctx, input, o, col, &d)
	default:
		err = errors.New("仅支持 .xlsx / .csv；.xls 请先另存")
	}
	return d, err
}

type richText struct {
	T    string `xml:"t"`
	Runs []struct {
		T string `xml:"t"`
	} `xml:"r"`
}

func (r richText) text() string {
	var s strings.Builder
	s.WriteString(r.T)
	for _, v := range r.Runs {
		s.WriteString(v.T)
	}
	return s.String()
}

type xmlCell struct {
	Ref     string   `xml:"r,attr"`
	Type    string   `xml:"t,attr"`
	Formula *string  `xml:"f"`
	Value   string   `xml:"v"`
	Inline  richText `xml:"is"`
}

func readXLSX(ctx context.Context, input []byte, o Options, col int, d *Data) error {
	z, err := zip.NewReader(bytes.NewReader(input), int64(len(input)))
	if err != nil {
		return errors.New("XLSX ZIP 格式无效")
	}
	if len(z.File) > 4096 {
		return errors.New("XLSX 条目过多")
	}
	files := make(map[string]*zip.File)
	var total uint64
	for _, f := range z.File {
		total += f.UncompressedSize64
		if total > 128<<20 || f.UncompressedSize64 > 32<<20 {
			return errors.New("XLSX 解压内容超出预算")
		}
		if _, ok := files[f.Name]; ok {
			return errors.New("XLSX 含重复条目")
		}
		files[f.Name] = f
	}
	read := func(name string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f := files[name]
		if f == nil {
			return nil, errors.New("XLSX 缺少必要内容")
		}
		r, err := f.Open()
		if err != nil {
			return nil, errors.New("XLSX 条目无法读取")
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, 32<<20+1))
		if err != nil || len(b) > 32<<20 {
			return nil, errors.New("XLSX 条目损坏或超出预算")
		}
		return b, nil
	}
	wb, err := read("xl/workbook.xml")
	if err != nil {
		return err
	}
	var book struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"id,attr"`
		} `xml:"sheets>sheet"`
	}
	if xml.Unmarshal(wb, &book) != nil || len(book.Sheets) == 0 {
		return errors.New("XLSX 工作簿无效")
	}
	rels, err := read("xl/_rels/workbook.xml.rels")
	if err != nil {
		return err
	}
	var relationships struct {
		Items []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
			Type   string `xml:"Type,attr"`
		} `xml:"Relationship"`
	}
	if xml.Unmarshal(rels, &relationships) != nil {
		return errors.New("XLSX 工作表关系无效")
	}
	selected := 0
	found := o.Sheet == ""
	for i, s := range book.Sheets {
		d.Sheets = append(d.Sheets, s.Name)
		if s.Name == o.Sheet {
			selected = i
			found = true
		}
	}
	if !found {
		return errors.New("所选工作表不存在，请重新选择")
	}
	sheet := book.Sheets[selected]
	d.Sheet = sheet.Name
	var target string
	for _, r := range relationships.Items {
		if r.ID == sheet.ID {
			if r.Mode == "External" || !strings.HasSuffix(r.Type, "/worksheet") {
				return errors.New("不支持外部关系或非普通工作表")
			}
			target = r.Target
			break
		}
	}
	if target == "" {
		return errors.New("工作表关系缺失")
	}
	if strings.HasPrefix(target, "/") {
		target = strings.TrimPrefix(path.Clean(target), "/")
	} else {
		target = path.Clean(path.Join("xl", target))
	}
	if !strings.HasPrefix(target, "xl/") || strings.Contains(target, "\\") {
		return errors.New("工作表路径无效")
	}
	var shared []string
	if files["xl/sharedStrings.xml"] != nil {
		b, e := read("xl/sharedStrings.xml")
		if e != nil {
			return e
		}
		dec := xml.NewDecoder(bytes.NewReader(b))
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			token, e := dec.Token()
			if e == io.EOF {
				break
			}
			if e != nil {
				return errors.New("共享字符串 XML 无效")
			}
			if start, ok := token.(xml.StartElement); ok && start.Name.Local == "si" {
				var text richText
				if dec.DecodeElement(&text, &start) != nil {
					return errors.New("共享字符串无效")
				}
				shared = append(shared, text.text())
				if len(shared) > 1_000_000 {
					return errors.New("共享字符串过多")
				}
			}
		}
	}
	b, err := read(target)
	if err != nil {
		return err
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	row, seqCol := 0, 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, e := dec.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return errors.New("工作表 XML 无效")
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		if start.Name.Local == "row" {
			row++
			seqCol = 0
			for _, a := range start.Attr {
				if a.Name.Local == "r" {
					n, e := strconv.Atoi(a.Value)
					if e != nil || n < row || n > 1048576 {
						return errors.New("工作表行号无效")
					}
					row = n
				}
			}
			continue
		}
		if start.Name.Local != "c" {
			continue
		}
		var cell xmlCell
		if dec.DecodeElement(&cell, &start) != nil {
			return errors.New("单元格 XML 无效")
		}
		seqCol++
		if cell.Ref != "" {
			letters := strings.TrimRight(cell.Ref, "0123456789")
			seqCol, e = Column(letters)
			if e != nil {
				return e
			}
		}
		if row <= o.Skip || seqCol != col {
			continue
		}
		if len(d.Cells) >= MaxRows {
			return errors.New("清单超过 20000 条记录，请分批导入")
		}
		v := Cell{Row: row, Value: cell.Value, Kind: cell.Type}
		if cell.Formula != nil {
			v.Issue = "公式单元格，请将原始编号按文本填写"
		}
		switch cell.Type {
		case "s":
			n, e := strconv.Atoi(cell.Value)
			if e != nil || n < 0 || n >= len(shared) {
				return errors.New("共享字符串索引无效")
			}
			v.Value, v.Kind = shared[n], "text"
		case "inlineStr":
			v.Value, v.Kind = cell.Inline.text(), "text"
		case "str":
			v.Kind = "text"
		default:
			if cell.Value != "" && v.Issue == "" {
				v.Issue = "非文本单元格，编号可能已丢失精度或前导零"
			}
		}
		d.Cells = append(d.Cells, v)
	}
	return nil
}
