//go:build !windows

package workbench

import "os"

func protectDrafts(dir string) error { return os.Chmod(dir, 0700) }
