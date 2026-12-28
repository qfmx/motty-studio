//go:build !windows

package document

import "os"

func publishNew(stage, destination string) error { return os.Link(stage, destination) }
