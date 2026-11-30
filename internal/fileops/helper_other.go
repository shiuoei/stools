//go:build !windows

package fileops

import "os/exec"

func configureHelper(cmd *exec.Cmd) {}
