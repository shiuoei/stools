//go:build windows

package fileops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// MoveNoReplace opens the source relative to the retained root handle and
// renames it relative to the retained destination directory handle. There is no
// check-then-overwrite window, absolute-path fallback or hard-link requirement.
func MoveNoReplace(ctx context.Context, root *os.Root, old, target string, expected os.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if filepath.Base(old) != old {
		return errors.New("移动仅支持源目录当前层文件")
	}
	parent, err := root.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	dest, err := root.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer dest.Close()
	name, err := windows.NewNTUnicodeString(old)
	if err != nil {
		return err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(parent.Fd()), ObjectName: name}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var iosb windows.IO_STATUS_BLOCK
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, windows.DELETE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, &oa, &iosb, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return ntError(err)
	}
	f := os.NewFile(uintptr(handle), old)
	if f == nil {
		windows.CloseHandle(handle)
		return errors.New("无法保留源文件句柄")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(expected, st) || st.Size() != expected.Size() || !st.ModTime().Equal(expected.ModTime()) {
		return errors.New("源文件已变化，移动已停止")
	}
	utf16, err := windows.UTF16FromString(filepath.Base(target))
	if err != nil {
		return err
	}
	type renameInfo struct {
		Replace uint32
		Root    windows.Handle
		Length  uint32
		Name    [1]uint16
	}
	var header renameInfo
	nameBytes := (len(utf16) - 1) * 2
	buffer := make([]byte, max(int(unsafe.Sizeof(header)), int(unsafe.Offsetof(header.Name))+nameBytes))
	info := (*renameInfo)(unsafe.Pointer(&buffer[0]))
	info.Root, info.Length = windows.Handle(dest.Fd()), uint32(nameBytes)
	copy(unsafe.Slice(&info.Name[0], len(utf16)-1), utf16[:len(utf16)-1])
	if err := ctx.Err(); err != nil {
		return err
	}
	return ntError(windows.NtSetInformationFile(handle, &iosb, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation))
}

func ntError(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}
