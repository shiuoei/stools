package fileops

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRecycleProtocolHasNoDirectoryRecursionOrSilentSuccess(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "test.txt")
	if err := os.WriteFile(file, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}
	var in, out bytes.Buffer
	enc := json.NewEncoder(&in)
	_ = enc.Encode(recycleRequest{Path: dir})
	_ = enc.Encode(recycleRequest{Path: file})
	_ = enc.Encode(recycleRequest{Quit: true})
	calls := 0
	err := ServeRecycle(&in, &out, func(path string) error { calls++; return errors.New("recycling unavailable") })
	if err != nil || calls != 1 {
		t.Fatalf("protocol %d %v", calls, err)
	}
	dec := json.NewDecoder(&out)
	var ready, directory, result recycleResponse
	_ = dec.Decode(&ready)
	_ = dec.Decode(&directory)
	_ = dec.Decode(&result)
	if !ready.Ready || directory.OK || result.OK || result.Error != "recycling unavailable" {
		t.Fatal("unexpected recycle result")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("fell back to permanent deletion")
	}
}
