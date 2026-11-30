//go:build !windows

package portscan

import (
	"errors"
	"syscall"
)

func classifyPlatform(error) State { return Failed }
func resourceError(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.EADDRNOTAVAIL)
}
