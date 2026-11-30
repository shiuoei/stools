//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package directory

import (
	"os"
	"syscall"
)

func crossesVolume(root, entry os.FileInfo) bool {
	a, okA := root.Sys().(*syscall.Stat_t)
	b, okB := entry.Sys().(*syscall.Stat_t)
	return okA && okB && a.Dev != b.Dev
}
