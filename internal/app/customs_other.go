//go:build !windows

package app

func customsNoActivate(uintptr) error { return nil }
