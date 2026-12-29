//go:build !windows

package document

import "path/filepath"

func ResolveDirectory(path string) (string, error) { return filepath.EvalSymlinks(path) }
