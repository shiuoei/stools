package tabular

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemplateAndCSVRecords(t *testing.T) {
	dir := t.TempDir()
	xlsx := filepath.Join(dir, "template.xlsx")
	if err := ExportTemplate(context.Background(), xlsx); err != nil {
		t.Fatal(err)
	}
	d, err := Read(context.Background(), xlsx, Options{Column: "A", Skip: 2})
	if err != nil || len(d.Cells) != 1 || d.Cells[0].Kind != "text" || len(d.Sheets) != 1 {
		t.Fatalf("template read: %+v %v", d, err)
	}
	if _, err = Read(context.Background(), xlsx, Options{Sheet: "missing", Column: "A", Skip: 2}); err == nil {
		t.Fatal("silently switched worksheets")
	}
	csv := filepath.Join(dir, "编号.csv")
	input := "\ufeff标题\r\n编号,其他\r\n\"AB1234567890123456\",x\r\n\"line1\nline2\",y\r\n"
	os.WriteFile(csv, []byte(input), 0600)
	d, err = Read(context.Background(), csv, Options{Column: "A", Skip: 2})
	if err != nil || len(d.Cells) != 2 || d.Cells[0].Value != "AB1234567890123456" || d.Cells[1].Value != "line1\nline2" || d.Cells[1].Row != 4 {
		t.Fatalf("CSV logical records: %+v %v", d, err)
	}
	before, _ := os.ReadFile(xlsx)
	if err = ExportTemplate(context.Background(), xlsx); err == nil {
		t.Fatal("template overwrote existing file")
	}
	after, _ := os.ReadFile(xlsx)
	if !bytes.Equal(before, after) {
		t.Fatal("changed existing template")
	}
}
func TestXLSXCellTypesAndSparseRows(t *testing.T) {
	var template bytes.Buffer
	if err := WriteTemplate(&template); err != nil {
		t.Fatal(err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(template.Bytes()), int64(template.Len()))
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, f := range zr.File {
		w, _ := zw.Create(f.Name)
		if f.Name == "xl/worksheets/sheet1.xml" {
			io.WriteString(w, `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="4"><c r="A4" t="inlineStr"><is><r><t>00</t></r><r><t>123456789012345A</t></r></is></c></row><row r="7"><c r="A7"><v>123456789012345678</v></c></row><row r="8"><c r="A8" t="str"><f>"AB1234567890123456"</f><v>AB1234567890123456</v></c></row></sheetData></worksheet>`)
		} else {
			r, _ := f.Open()
			io.Copy(w, r)
			r.Close()
		}
	}
	zw.Close()
	p := filepath.Join(t.TempDir(), "cells.xlsx")
	os.WriteFile(p, b.Bytes(), 0600)
	d, err := Read(context.Background(), p, Options{Column: "A", Skip: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Cells) != 3 || !strings.HasPrefix(d.Cells[0].Value, "00") || d.Cells[0].Row != 4 || d.Cells[1].Issue == "" || d.Cells[2].Issue == "" {
		t.Fatalf("cell types: %+v", d.Cells)
	}
}
func TestInvalidAndCancelledInput(t *testing.T) {
	for _, v := range []string{"", "0", "XFE", "1.5", "A/"} {
		if _, err := Column(v); err == nil {
			t.Fatalf("accepted column %q", v)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := filepath.Join(t.TempDir(), "input.csv")
	os.WriteFile(p, []byte("AB1234567890123456"), 0600)
	if _, err := Read(ctx, p, Options{Column: "A"}); err == nil {
		t.Fatal("ignored cancellation")
	}
}
