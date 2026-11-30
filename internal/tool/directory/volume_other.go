//go:build !(aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris)

package directory

import "os"

// Windows directory volume mounts are reparse points, rejected by isLink.
func crossesVolume(root, entry os.FileInfo) bool { return false }
