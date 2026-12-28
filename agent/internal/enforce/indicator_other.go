//go:build !windows

package enforce

import "errors"

// RunIndicator exists only on Windows; the dry-run platform pretends.
func RunIndicator(text, beatPath string) error {
	return errors.New("the on-screen badge is Windows-only")
}
