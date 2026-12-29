//go:build !windows

package workspace

import "errors"

func recycle(string) error { return errors.New("Recycle Bin unavailable on this platform") }
