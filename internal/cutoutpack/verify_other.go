//go:build !windows || !amd64

package cutoutpack

import (
	"context"
	"os"
)

// Native components are available on Windows x64 only.
func Hold(context.Context, string) (func(), error) { return nil, errInvalid }
func checkSpace(string, uint64) error              { return errInvalid }
func singleLink(*os.File) bool                     { return false }
func lockFile(*os.File) error                      { return errInvalid }
