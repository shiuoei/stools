package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStoreRoundTripAndReplace(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "nested", "settings.json")}
	if got, err := s.Load(); err != nil || !reflect.DeepEqual(got, Default()) {
		t.Fatalf("missing: %+v %v", got, err)
	}
	for _, theme := range []string{"dark", "light", "system"} {
		p := Default()
		p.Theme = theme
		if err := s.Save(p); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Load(); err != nil || !reflect.DeepEqual(got, p) {
			t.Fatalf("round trip: %+v %v", got, err)
		}
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(s.Path), ".settings-*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary files: %v %v", files, err)
	}
}

func TestCorruptAndFutureSettingsArePreserved(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	for _, data := range []string{`{`, `{"version":2,"theme":"dark"}`, `{"version":1,"theme":"invalid"}`, `{"version":1,"theme":"light"} {}`} {
		if err := os.WriteFile(s.Path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Load(); err == nil || !reflect.DeepEqual(got, Default()) {
			t.Fatalf("got %+v %v", got, err)
		}
		got, err := os.ReadFile(s.Path)
		if err != nil || string(got) != data {
			t.Fatalf("modified invalid settings: %s %v", got, err)
		}
	}
}

func TestFavoritesCompatibilityAndSnapshotIsolation(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	if err := os.WriteFile(s.Path, []byte(`{"version":1,"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := s.Load()
	if err != nil || p.Theme != "dark" || len(p.Favorites) != 0 {
		t.Fatalf("old preferences: %+v %v", p, err)
	}
	p.Favorites = []string{"json.format", "image.annotate"}
	snapshot := p.Clone()
	p.Favorites[0] = "screen.capture"
	if snapshot.Favorites[0] != "json.format" {
		t.Fatal("worker preference snapshot aliases UI state")
	}
	if err := s.Save(snapshot); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(); err != nil || !reflect.DeepEqual(got, snapshot) {
		t.Fatalf("favorite round trip: %+v %v", got, err)
	}
	for _, ids := range [][]string{{""}, {"bad\nid"}, {"same", "same"}, make([]string, 513)} {
		snapshot.Favorites = ids
		if snapshot.Validate() == nil {
			t.Fatalf("accepted invalid favorites %+v", ids)
		}
	}
}

func TestLegacyCaptureFavoritesMerge(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	old := `{"version":1,"theme":"dark","favorites":["screen.delay","json.format","screen.capture","image.clipboard","image.annotate"]}`
	if err := os.WriteFile(s.Path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := s.Load()
	if err != nil || !reflect.DeepEqual(p.Favorites, []string{"image.annotate", "json.format"}) {
		t.Fatalf("favorites did not merge in order: %+v %v", p.Favorites, err)
	}
	data, err := os.ReadFile(s.Path)
	if err != nil || string(data) != old {
		t.Fatal("loading preferences should not rewrite the existing file")
	}
	if err := s.Save(p); err != nil {
		t.Fatal(err)
	}
	if restored, err := s.Load(); err != nil || !reflect.DeepEqual(restored, p) {
		t.Fatal("merged favorite did not survive save/load")
	}
}
