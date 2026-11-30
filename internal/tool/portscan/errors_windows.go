package portscan

import (
	"errors"
	"golang.org/x/sys/windows"
)

func classifyPlatform(err error) State {
	if errors.Is(err, windows.WSAECONNREFUSED) {
		return Refused
	}
	if errors.Is(err, windows.WSAETIMEDOUT) {
		return TimedOut
	}
	if errors.Is(err, windows.WSAEHOSTUNREACH) || errors.Is(err, windows.WSAENETUNREACH) {
		return Unreachable
	}
	return Failed
}
func resourceError(err error) bool {
	return errors.Is(err, windows.WSAEMFILE) || errors.Is(err, windows.WSAENOBUFS) || errors.Is(err, windows.WSAEADDRNOTAVAIL)
}
