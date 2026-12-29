//go:build !linux && !windows

package workspace

import "errors"

func moveExclusive(root, from, to string) error { return errors.New("exclusive rename unavailable") }
