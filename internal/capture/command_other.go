//go:build !windows

package capture

import "os/exec"

func configureCommand(*exec.Cmd) {}
