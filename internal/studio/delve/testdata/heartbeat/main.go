// Standalone, disposable target for Windows detach safety checks.
package main

import (
	"os"
	"time"
)

func main() {
	for tick := 0; ; tick++ {
		os.Stdout.Write([]byte{byte(tick)})
		time.Sleep(50 * time.Millisecond)
	}
}
