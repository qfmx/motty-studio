package golang

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestST027RealSDK(t *testing.T) {
	name := "go"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	sdk := filepath.Join(runtime.GOROOT(), "bin", name)
	if _, err := os.Stat(sdk); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	config := map[string]Selection{"go": {sdk, "Explicit"}, "dlv": {filepath.Join(root, "missing"), "Explicit"}, "gopls": {filepath.Join(root, "missing"), "Explicit"}}
	result := Discover(t.Context(), root, config, true)
	if tool := result.Tools["go"]; !strings.HasPrefix(tool.Version, "go version") || tool.Problem != "" {
		t.Fatal(tool)
	}
	if result.Tools["dlv"].Problem == "" {
		t.Fatal("invalid override silently fell back")
	}
	if _, err := executable(filepath.Dir(sdk), sdk); err == nil {
		t.Fatal("accepted local binary")
	}
}
