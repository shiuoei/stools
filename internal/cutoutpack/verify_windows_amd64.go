package cutoutpack

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Hold the verified directory and files against rename/replacement until ORT exits.
func Hold(ctx context.Context, dir string) (func(), error) {
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
		return nil, errInvalid
	}
	var held []*os.File
	release := func() {
		for _, f := range held {
			_ = f.Close()
		}
	}
	open := func(name string, flags, share uint32) (*os.File, error) {
		p, e := windows.UTF16PtrFromString(name)
		if e != nil {
			return nil, e
		}
		h, e := windows.CreateFile(p, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|flags, 0)
		if e != nil {
			return nil, e
		}
		f := os.NewFile(uintptr(h), name)
		held = append(held, f)
		var st windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(h, &st) != nil || st.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return nil, errInvalid
		}
		return f, nil
	}
	if _, err := open(dir, windows.FILE_FLAG_BACKUP_SEMANTICS, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE); err != nil {
		release()
		return nil, err
	}
	if strings.HasPrefix(filepath.Base(dir), Version+"-") || strings.HasPrefix(filepath.Base(dir), ".install-") {
		files, err := os.ReadDir(dir)
		if err != nil || len(files) != 2 {
			release()
			return nil, errInvalid
		}
	}
	for _, a := range []artifact{engine, model} {
		f, err := open(filepath.Join(dir, a.name), 0, windows.FILE_SHARE_READ)
		if err == nil {
			err = a.verify(ctx, f, io.Discard)
		}
		if err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func singleLink(f *os.File) bool {
	var st windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &st) == nil && st.NumberOfLinks == 1 && st.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func checkSpace(dir string, needed uint64) error {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	var available uint64
	if err = windows.GetDiskFreeSpaceEx(p, &available, nil, nil); err != nil {
		return err
	}
	if available < needed {
		return ErrSpace
	}
	return nil
}

func lockFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
