//go:build !windows

package delve

import (
	"context"
	"errors"
)

func (Config) process(uint32) (Process, error) {
	return Process{}, errors.New("local attach requires Windows")
}
func (Config) Processes(context.Context, uint32) ([]Process, error) {
	return nil, errors.New("local attach requires Windows")
}
