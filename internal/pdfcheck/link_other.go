//go:build !windows

package pdfcheck

import "os"

func linked(st os.FileInfo) bool { return st.Mode()&os.ModeSymlink != 0 }
