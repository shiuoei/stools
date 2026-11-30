package pdfcheck

import (
	"bytes"
	"context"
	"github.com/shiuoei/stools/internal/testfixture"
	"os"
	"path/filepath"
	"testing"
)

func TestReadOnlyVerification(t *testing.T) {
	dir := t.TempDir()
	input := testfixture.PDF()
	path := filepath.Join(dir, "synthetic.pdf")
	os.WriteFile(path, input, 0600)
	out, err := Verify(context.Background(), dir, "synthetic.pdf")
	if err != nil || out.Bytes != int64(len(input)) {
		t.Fatalf("valid PDF: %+v %v", out, err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(input, after) {
		t.Fatal("PDF was rewritten")
	}
	for name, body := range map[string]string{"login.pdf": "<html>login required</html>", "empty.pdf": "", "broken.pdf": "%PDF-1.4\ninvalid\n%%EOF"} {
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0600)
		if _, err := Verify(context.Background(), dir, name); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	if _, err := Verify(context.Background(), dir, "../synthetic.pdf"); err == nil {
		t.Fatal("accepted path traversal")
	}
}
func TestCancelledVerification(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "doc.pdf"), testfixture.PDF(), 0600)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Verify(ctx, dir, "doc.pdf"); err == nil {
		t.Fatal("ignored cancellation")
	}
}
