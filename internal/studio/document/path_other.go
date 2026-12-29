//go:build !windows

package document

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func ResolveDirectory(path string) (string, error) { return filepath.EvalSymlinks(path) }
func fileIdentity(info os.FileInfo) string {
	i := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", i.Dev, i.Ino)
}
