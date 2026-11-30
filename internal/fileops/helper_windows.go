//go:build windows

package fileops

import (
	"os/exec"
	"syscall"
)

func configureHelper(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
}
