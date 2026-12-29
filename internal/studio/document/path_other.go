//go:build !windows

package document

import "path/filepath"

func resolveDirectory(path string) (string, error) { return filepath.EvalSymlinks(path) }
