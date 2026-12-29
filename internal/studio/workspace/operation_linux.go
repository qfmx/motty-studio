package workspace

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

func moveExclusive(root, from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, filepath.Join(root, from), unix.AT_FDCWD, filepath.Join(root, to), unix.RENAME_NOREPLACE)
}
