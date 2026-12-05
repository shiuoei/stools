package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func signedFixture(t *testing.T) (string, Config, Manifest, ed25519.PrivateKey) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	cfg.Version, cfg.Slug = "1.0.0", "stools"
	cfg.Updates.GitHub, cfg.Updates.TagPrefix, cfg.Updates.PublicKey = "shiuoei/stools", "v", base64.StdEncoding.EncodeToString(pub)
	dir := t.TempDir()
	body := []byte("signed archive fixture")
	name := "stools-1.0.0-windows-amd64.tar.gz"
	if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "install.ps1"), []byte("installer script"), 0o600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(body)
	manifest := Manifest{Version: cfg.Version, Artifact: Artifact{
		URL:  "https://github.com/shiuoei/stools/releases/download/v1.0.0/" + name,
		Size: int64(len(body)), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, hash[:])),
	}}
	writeManifest(t, dir, manifest)
	return dir, cfg, manifest, key
}

func writeManifest(t *testing.T, dir string, manifest Manifest) {
	t.Helper()
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update-windows-amd64.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestVerifySignedArchiveAndDelta(t *testing.T) {
	dir, cfg, manifest, key := signedFixture(t)
	name := "stools-0.9.0-to-1.0.0-windows-amd64.delta"
	body := []byte("signed delta fixture")
	if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(body)
	manifest.Deltas = []Delta{{From: "0.9.0", Artifact: Artifact{URL: "https://github.com/shiuoei/stools/releases/download/v1.0.0/" + name, Size: int64(len(body)), Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, hash[:]))}}}
	writeManifest(t, dir, manifest)
	names, err := VerifyBundle(dir, cfg)
	if err != nil || len(names) != 4 {
		t.Fatalf("verified assets %v: %v", names, err)
	}
	manifest.Deltas = append(manifest.Deltas, manifest.Deltas[0])
	writeManifest(t, dir, manifest)
	if _, err := VerifyBundle(dir, cfg); err == nil {
		t.Fatal("duplicate delta accepted")
	}
	manifest.Deltas = manifest.Deltas[:1]
	writeManifest(t, dir, manifest)
	if err := os.WriteFile(filepath.Join(dir, name), []byte("tampered delta bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyBundle(dir, cfg); err == nil {
		t.Fatal("tampered delta accepted")
	}
}

func TestRejectsInvalidSignedArtifacts(t *testing.T) {
	for _, mode := range []string{"tampered", "wrong key", "bad signature", "bad URL", "wrong version", "size", "missing archive", "missing script", "missing manifest", "duplicate delta"} {
		t.Run(mode, func(t *testing.T) {
			dir, cfg, manifest, _ := signedFixture(t)
			switch mode {
			case "tampered":
				if err := os.WriteFile(filepath.Join(dir, "stools-1.0.0-windows-amd64.tar.gz"), []byte("signed archive fixturE"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "wrong key":
				pub, _, err := ed25519.GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				cfg.Updates.PublicKey = base64.StdEncoding.EncodeToString(pub)
			case "bad signature":
				manifest.Signature = "invalid"
			case "bad URL":
				manifest.URL = strings.Replace(manifest.URL, "github.com", "github.com.evil.example", 1)
			case "wrong version":
				manifest.Version = "2.0.0"
			case "size":
				manifest.Size++
			case "missing archive":
				if err := os.Remove(filepath.Join(dir, "stools-1.0.0-windows-amd64.tar.gz")); err != nil {
					t.Fatal(err)
				}
			case "missing script":
				if err := os.Remove(filepath.Join(dir, "install.ps1")); err != nil {
					t.Fatal(err)
				}
			case "missing manifest":
				if err := os.Remove(filepath.Join(dir, "update-windows-amd64.json")); err != nil {
					t.Fatal(err)
				}
				if _, err := VerifyBundle(dir, cfg); err == nil {
					t.Fatal("missing manifest accepted")
				}
				return
			case "duplicate delta":
				manifest.Deltas = []Delta{{From: cfg.Version}}
			}
			writeManifest(t, dir, manifest)
			if _, err := VerifyBundle(dir, cfg); err == nil {
				t.Fatalf("accepted %s", mode)
			}
		})
	}
}

func TestSigningKeyMatchesAndErrorsHideKey(t *testing.T) {
	_, cfg, _, key := signedFixture(t)
	private := base64.StdEncoding.EncodeToString(key)
	if err := CheckSigningKey(cfg.Updates.PublicKey, private); err != nil {
		t.Fatal(err)
	}
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "not-a-key", base64.StdEncoding.EncodeToString(other)} {
		err := CheckSigningKey(cfg.Updates.PublicKey, bad)
		if err == nil || strings.Contains(err.Error(), private) || (len(bad) > 20 && strings.Contains(err.Error(), bad)) {
			t.Fatal("missing or unsafe signing key error")
		}
	}
	if err := CheckSigningKey("invalid", private); err == nil {
		t.Fatal("invalid public key accepted")
	}
}
