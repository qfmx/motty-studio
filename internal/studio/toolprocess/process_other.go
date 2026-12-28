//go:build !windows && !unix

package toolprocess

import (
	"errors"
	"os/exec"
)

func startProcess(*exec.Cmd) (func(), error) {
	return nil, errors.New("local tool processes are not supported on this platform")
}
