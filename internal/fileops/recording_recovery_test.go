package fileops

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoveryCopyPreservesOriginalAndNeverOverwrites(t *testing.T) {
	box := func(kind string, payload []byte) []byte {
		b := make([]byte, 8+len(payload))
		binary.BigEndian.PutUint32(b, uint32(len(b)))
		copy(b[4:], kind)
		copy(b[8:], payload)
		return b
	}
	base := append(box("ftyp", []byte("iso6test")), box("moov", box("mvex", nil))...)
	base = append(base, box("moof", nil)...)
	base = append(base, box("mdat", []byte("synthetic fragment"))...)
	original := append(bytes.Clone(base), []byte("broken")...)
	source := filepath.Join(t.TempDir(), "source.mp4")
	target := filepath.Join(t.TempDir(), "recovered.mp4")
	if err := os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverRecordingPrefix(context.Background(), source, target, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, base) {
		t.Fatal("recovery copied incomplete bytes")
	}
	if err := RecoverRecordingPrefix(context.Background(), source, target, nil); err == nil {
		t.Fatal("recovery overwrote target")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RecoverRecordingPrefix(ctx, source, filepath.Join(t.TempDir(), "canceled.mp4"), nil); err == nil {
		t.Fatal("canceled recovery copied data")
	}
	if got, err := os.ReadFile(source); err != nil || !bytes.Equal(got, original) {
		t.Fatal("recovery changed original")
	}
}
