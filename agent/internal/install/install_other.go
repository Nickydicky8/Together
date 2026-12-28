//go:build !windows

package install

import "errors"

var errWindowsOnly = errors.New("install/uninstall only work on Windows")

func Install(string) error         { return errWindowsOnly }
func Uninstall(string, bool) error { return errWindowsOnly }
