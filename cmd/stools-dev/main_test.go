package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("STOOLS_DEV_TEST_CHILD") == "fail" {
		os.Exit(7)
	}
	if os.Getenv("STOOLS_DEV_TEST_CHILD") == "success" {
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestSupervisorPreservesChildResult(t *testing.T) {
	for _, mode := range []string{"success", "fail"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("STOOLS_DEV_TEST_CHILD", mode)
			root := t.TempDir()
			stage := filepath.Join(root, "build", "releases", "_work", "source-test")
			if err := os.MkdirAll(stage, 0o755); err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			err = run(root, stage, exe, false)
			if mode == "success" && err != nil {
				t.Fatal(err)
			}
			if mode == "fail" {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 7 {
					t.Fatalf("lost child failure: %v", err)
				}
			}
		})
	}
}
