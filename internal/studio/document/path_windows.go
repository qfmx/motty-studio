package document

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// EvalSymlinks normalizes spelling and short names but may leave junctions
// intact. Resolve the parent by handle even for a not-yet-created Save As file.
func ResolveDirectory(path string) (string, error) {
	dir, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(dir.Fd()), &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if n >= uint32(len(buf)) {
			buf = make([]uint16, n+1)
			continue
		}
		name := windows.UTF16ToString(buf[:n])
		if rest, ok := strings.CutPrefix(name, `\\?\UNC\`); ok {
			return `\\` + rest, nil
		}
		return strings.TrimPrefix(name, `\\?\`), nil
	}
}
func fileIdentity(info os.FileInfo) string {
	return fmt.Sprint(info.Sys().(*syscall.Win32FileAttributeData).CreationTime.Nanoseconds())
}
