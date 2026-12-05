// Package update verifies MyGo's signed build artifacts before publication.
// Runtime checking and installation are owned by MyGo's native updater plugin.
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type Config struct {
	Version string `json:"version"`
	Slug    string `json:"slug"`
	Updates struct {
		PublicKey string `json:"publicKey"`
		GitHub    string `json:"github"`
		TagPrefix string `json:"tagPrefix"`
	} `json:"updates"`
}

type Artifact struct {
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	Signature string `json:"signature"`
}

type Delta struct {
	Artifact
	From string `json:"from"`
}

type Manifest struct {
	Artifact
	Version string  `json:"version"`
	Deltas  []Delta `json:"deltas"`
}

func publicKey(text string) (ed25519.PublicKey, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("invalid configured update public key")
	}
	return ed25519.PublicKey(key), nil
}

// CheckSigningKey never returns the key material in diagnostics.
func CheckSigningKey(public, private string) error {
	pub, err := publicKey(public)
	if err != nil {
		return err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(private))
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return errors.New("MYGO_UPDATER_PRIVATE_KEY is missing or invalid")
	}
	derived := ed25519.NewKeyFromSeed(key[:ed25519.SeedSize])
	if !derived.Public().(ed25519.PublicKey).Equal(pub) || !ed25519.PrivateKey(key).Equal(derived) {
		return errors.New("update signing key does not match the configured public key")
	}
	return nil
}

func artifactName(cfg Config, raw, expected string) (string, error) {
	u, err := url.Parse(raw)
	prefix := cfg.Updates.TagPrefix
	if prefix == "" {
		prefix = "v"
	}
	wantPath := "/" + cfg.Updates.GitHub + "/releases/download/" + prefix + cfg.Version + "/" + expected
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != wantPath {
		return "", errors.New("update artifact URL does not match this repository and release")
	}
	if path.Base(expected) != expected || strings.ContainsAny(expected, `\:`) {
		return "", errors.New("invalid update artifact name")
	}
	return expected, nil
}

func verifyFile(dir, name string, a Artifact, key ed25519.PublicKey) error {
	if a.Size <= 0 || a.Size > 1<<30 {
		return errors.New("invalid update artifact size")
	}
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return fmt.Errorf("missing update artifact %s", name)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.Size {
		return fmt.Errorf("update artifact size mismatch: %s", name)
	}
	hash := sha256.New()
	if n, err := io.Copy(hash, io.LimitReader(f, a.Size+1)); err != nil || n != a.Size {
		return fmt.Errorf("unable to hash update artifact: %s", name)
	}
	signature, err := base64.StdEncoding.DecodeString(a.Signature)
	if err != nil || !ed25519.Verify(key, hash.Sum(nil), signature) {
		return fmt.Errorf("invalid update signature: %s", name)
	}
	return nil
}

// VerifyBundle follows MyGo v0.10: manifests carry signatures of each artifact's
// SHA-256 digest. The manifest JSON itself has no independent signature.
func VerifyBundle(dir string, cfg Config) ([]string, error) {
	key, err := publicKey(cfg.Updates.PublicKey)
	if err != nil {
		return nil, err
	}
	if cfg.Version == "" || cfg.Slug == "" || strings.Count(cfg.Updates.GitHub, "/") != 1 {
		return nil, errors.New("invalid update configuration")
	}
	manifestName := "update-windows-amd64.json"
	f, err := os.Open(filepath.Join(dir, manifestName))
	if err != nil {
		return nil, errors.New("signed update manifest missing; rebuild with MYGO_UPDATER_PRIVATE_KEY")
	}
	data, readErr := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(data) > 1<<20 {
		return nil, errors.New("invalid update manifest size")
	}
	var manifest Manifest
	if json.Unmarshal(data, &manifest) != nil || manifest.Version != cfg.Version {
		return nil, errors.New("update manifest version does not match application version")
	}
	name, err := artifactName(cfg, manifest.URL, cfg.Slug+"-"+cfg.Version+"-windows-amd64.tar.gz")
	if err != nil {
		return nil, err
	}
	if err := verifyFile(dir, name, manifest.Artifact, key); err != nil {
		return nil, err
	}
	names := []string{name}
	seen := map[string]bool{name: true}
	for _, delta := range manifest.Deltas {
		if delta.From == "" || delta.From == cfg.Version {
			return nil, errors.New("invalid delta source version")
		}
		name, err := artifactName(cfg, delta.URL, cfg.Slug+"-"+delta.From+"-to-"+cfg.Version+"-windows-amd64.delta")
		if err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, errors.New("duplicate delta update")
		}
		seen[name] = true
		if err := verifyFile(dir, name, delta.Artifact, key); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	if info, err := os.Stat(filepath.Join(dir, "install.ps1")); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("MyGo install.ps1 is missing")
	}
	return append(names, "install.ps1", manifestName), nil
}
