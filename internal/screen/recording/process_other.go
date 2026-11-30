//go:build !windows

package recording

import "os/exec"

func configure(*exec.Cmd)                     {}
func supervise(cmd *exec.Cmd) (func(), error) { return func() { _ = cmd.Process.Kill() }, nil }
