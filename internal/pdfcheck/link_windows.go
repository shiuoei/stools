package pdfcheck

import (
	"os"
	"syscall"
)

func linked(st os.FileInfo) bool {
	if v, ok := st.Sys().(*syscall.Win32FileAttributeData); ok && v.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return true
	}
	return st.Mode()&os.ModeSymlink != 0
}
