package cutoutproc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/shiuoei/stools/internal/tool/cutout"
)

func TestExchangeRejectsUnexpectedReplies(t *testing.T) {
	var response bytes.Buffer
	for _, v := range []any{header{0x31545543, 1, 2, 9, 0}, header{0x31545543, 1, 4, 9, 4}, float32(0.5)} {
		if err := binary.Write(&response, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	var request bytes.Buffer
	run := func(data []byte) ([]float32, error) {
		request.Reset()
		return exchange(&request, bytes.NewReader(data), 9, []float32{0, 1, 0})
	}
	raw := response.Bytes()
	values, err := run(raw)
	if err != nil || len(values) != 1 || values[0] != 0.5 || request.Len() != 52 {
		t.Fatal("bad round trip")
	}
	for _, idx := range []int{0, 4, 6, 8, 16, 20, 24, 26, 28, 36} {
		bad := bytes.Clone(raw)
		bad[idx] ^= 1
		if _, err := run(bad); err == nil {
			t.Fatal("invalid header accepted")
		}
	}
	for _, bad := range [][]byte{raw[:10], raw[:len(raw)-1], append(bytes.Clone(raw), 1)} {
		if _, err := run(bad); err == nil {
			t.Fatal("invalid length accepted")
		}
	}
}

func TestCanceledWorkerCannotStart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := Run(ctx, t.TempDir(), cutout.U2Net, 1, make([]float32, 3*320*320))
	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled request should never start")
	}
}
