//go:build !windows

package workbench

import "time"

var benchStart = time.Now()

func benchNow() time.Duration { return time.Since(benchStart) }
