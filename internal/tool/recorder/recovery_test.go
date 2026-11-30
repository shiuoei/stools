package recorder

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
)

func testBox(kind string, data []byte) []byte {
	b := make([]byte, 8+len(data))
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	copy(b[4:], kind)
	copy(b[8:], data)
	return b
}

func TestRecoveryKeepsOnlyCompleteFragmentPrefix(t *testing.T) {
	init := append(testBox("ftyp", []byte("iso6xxxx")), testBox("moov", testBox("mvex", nil))...)
	complete := append(testBox("moof", nil), testBox("mdat", []byte("generated sample"))...)
	base := append(bytes.Clone(init), complete...)
	for _, tail := range [][]byte{nil, []byte{1, 2, 3}, testBox("moof", nil), append(testBox("moof", nil), testBox("mdat", []byte("truncated"))[:12]...)} {
		data := append(bytes.Clone(base), tail...)
		prefix, err := RecoverablePrefix(context.Background(), bytes.NewReader(data), int64(len(data)))
		if err != nil || prefix != int64(len(base)) {
			t.Fatal("recovery included incomplete tail or lost complete fragment")
		}
	}
	for _, data := range [][]byte{init, testBox("ftyp", nil), append(testBox("ftyp", nil), testBox("moov", nil)...), bytes.Repeat([]byte{0xff}, 32)} {
		if _, err := RecoverablePrefix(context.Background(), bytes.NewReader(data), int64(len(data))); err == nil {
			t.Fatal("uninitialized or incomplete file accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RecoverablePrefix(ctx, bytes.NewReader(base), int64(len(base))); err == nil {
		t.Fatal("canceled scan continued")
	}
}
