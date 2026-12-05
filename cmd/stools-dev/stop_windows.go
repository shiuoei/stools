package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

func stopProcess(p *os.Process) error {
	cmd := exec.Command("taskkill", "/PID", strconv.Itoa(p.Pid), "/T", "/F")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if err := cmd.Run(); err != nil {
		return p.Kill()
	}
	return nil
}
