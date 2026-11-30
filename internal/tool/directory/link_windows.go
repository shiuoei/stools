//go:build windows

package directory

import (
	"os"
	"syscall"
)

func isLink(info os.FileInfo) bool {
	if st, ok := info.Sys().(*syscall.Win32FileAttributeData); ok && st.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return true
	}
	return info.Mode()&os.ModeSymlink != 0
}
