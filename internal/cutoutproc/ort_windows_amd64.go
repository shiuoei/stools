package cutoutproc

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"

	"github.com/shiuoei/stools/internal/cutoutpack"
	"github.com/shiuoei/stools/internal/ortcpu"
)

const WorkerFlag = "--stools-cutout-worker"

func infer(dir string, input []float32) ([]float32, error) {
	release, err := cutoutpack.Hold(context.Background(), dir)
	if err != nil {
		return nil, err
	}
	defer release()
	session, err := ortcpu.Open(filepath.Join(dir, "onnxruntime.dll"), filepath.Join(dir, "model.onnx"))
	if err != nil {
		return nil, err
	}
	defer session.Close()
	result, err := session.Run("input.1", "1959", input, []int64{1, 3, 320, 320}, []int64{1, 1, 320, 320})
	if err != nil {
		return nil, err
	}
	for i, v := range result {
		if math.IsNaN(float64(v)) || v < -1e-6 || v > 1.000001 {
			return nil, invalid
		}
		result[i] = max(0, min(1, v))
	}
	return result, nil
}

func Serve(dir string, r io.Reader, w io.Writer) error {
	var h header
	if binary.Read(r, binary.LittleEndian, &h) != nil || h.ID == 0 || h != (header{0x31545543, 1, 1, h.ID, 0}) {
		return invalid
	}
	h.Kind = 2
	if binary.Write(w, binary.LittleEndian, h) != nil {
		return invalid
	}
	var got header
	h.Kind, h.Length = 3, 3*320*320*4
	if binary.Read(r, binary.LittleEndian, &got) != nil || h != got {
		return invalid
	}
	input := make([]float32, 3*320*320)
	if binary.Read(r, binary.LittleEndian, input) != nil {
		return invalid
	}
	values, err := infer(dir, input)
	if err != nil {
		return err
	}
	h.Kind, h.Length = 4, 320*320*4
	if binary.Write(w, binary.LittleEndian, h) != nil {
		return invalid
	}
	return binary.Write(w, binary.LittleEndian, values)
}

// HandleWorker runs before the app's single-instance lock, settings or logging.
func HandleWorker() {
	if len(os.Args) == 3 && os.Args[1] == WorkerFlag {
		if Serve(os.Args[2], os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
}
