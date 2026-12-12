package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowPreferencesUpgradeAndValidation(t *testing.T) {
	store := Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	fresh, err := store.Load()
	if err != nil || fresh.Window.CloseAction != "tray" || fresh.Window.HideOnLogin {
		t.Fatalf("fresh defaults: %+v %v", fresh.Window, err)
	}
	for _, tc := range []struct {
		data, action  string
		hidden, valid bool
	}{
		{`{"version":1,"theme":"dark"}`, "exit", false, true},
		{`{"version":1,"theme":"dark","window":{"hideOnLogin":true}}`, "exit", true, true},
		{`{"version":1,"theme":"light","window":{"closeAction":"tray","hideOnLogin":true}}`, "tray", true, true},
		{`{"version":1,"theme":"dark","window":{"closeAction":""}}`, "", false, false},
		{`{"version":1,"theme":"dark","window":{"closeAction":"unknown"}}`, "", false, false},
		{`{"version":1,"theme":"dark","window":null}`, "", false, false},
		{`{"version":1,"theme":"dark","window":{"closeAction":null}}`, "", false, false},
	} {
		if err := os.WriteFile(store.Path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := store.Load()
		if (err == nil) != tc.valid {
			t.Fatalf("validation: %s %v", tc.data, err)
		}
		if tc.valid && (got.Window.CloseAction != tc.action || got.Window.HideOnLogin != tc.hidden) {
			t.Fatalf("upgrade: %+v", got.Window)
		}
		data, err := os.ReadFile(store.Path)
		if err != nil || string(data) != tc.data {
			t.Fatal("loading changed existing preferences")
		}
	}
	if err := store.Save(fresh); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Load(); err != nil || got.Window != fresh.Window {
		t.Fatalf("round trip: %+v %v", got.Window, err)
	}
}
