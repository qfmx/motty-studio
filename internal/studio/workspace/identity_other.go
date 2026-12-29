//go:build !windows

package workspace

import (
	"fmt"
	"syscall"
)

func (r Root) StorageID() string {
	if r.info == nil {
		return ""
	}
	i := r.info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%x-%x", i.Dev, i.Ino)
}

func ProcessAlive(pid int) bool { return syscall.Kill(pid, 0) != syscall.ESRCH }
