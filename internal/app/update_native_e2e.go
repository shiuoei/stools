//go:build windows && e2e

package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"

	"github.com/egoist/mygo"
)

// This source exists only in the isolated native smoke-test build. It offers
// an update signed by a different key, so installation must reject it.
func init() {
	if os.Getenv("STOOLS_TEST_UPDATER") == "1" {
		mygo.Updater.SetSource(nativeTestUpdateSource{})
	}
}

type nativeTestUpdateSource struct{}

var nativeTestUpdatePayload = []byte("STools native updater rejection fixture")

func (nativeTestUpdateSource) Manifest(context.Context, bool) (io.ReadCloser, error) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize))
	digest := sha256.Sum256(nativeTestUpdatePayload)
	manifest, err := json.Marshal(map[string]any{
		"version": "99.0.0", "notes": "原生更新签名校验测试",
		"url":       "https://github.com/shiuoei/stools/releases/download/v99.0.0/test.tar.gz",
		"size":      len(nativeTestUpdatePayload),
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, digest[:])),
	})
	return io.NopCloser(bytes.NewReader(manifest)), err
}

func (nativeTestUpdateSource) Open(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(nativeTestUpdatePayload)), nil
}
