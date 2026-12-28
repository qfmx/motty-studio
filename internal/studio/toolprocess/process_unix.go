//go:build unix

package toolprocess

import (
	"os/exec"
	"sync"
	"syscall"
)

func startProcess(cmd *exec.Cmd) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	return sync.OnceFunc(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) }), nil
}
