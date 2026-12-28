package delve

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExplicitDebugSourceBoundary(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(root, "cmd", "main")
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "dlv")
	defaultConfig, err := New(exe, pkg)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "internal", "编辑器", "file.go")
	if defaultConfig.CanDebug(file) || defaultConfig.CanDebug(filepath.Join(pkg, "sub", "file.go")) || !defaultConfig.CanDebug(filepath.Join(pkg, "main.go")) {
		t.Fatal("the default trust boundary must remain the main package")
	}
	cfg, err := NewProject(exe, pkg, root)
	if err != nil || !cfg.CanDebug(file) || cfg.Dir != pkg {
		t.Fatalf("cross-package source rejected or target changed: %+v (%v)", cfg, err)
	}
	for _, invalid := range []string{"file.go", filepath.Join(root+"-other", "file.go"), filepath.Join(root, "foo_test.go"), filepath.Join(root, "go.mod")} {
		if cfg.CanDebug(invalid) {
			t.Errorf("accepted %q", invalid)
		}
	}
	for _, invalid := range []string{".", t.TempDir()} {
		if _, err := NewProject(exe, pkg, invalid); err == nil {
			t.Fatalf("accepted root %q unrelated to the launch target", invalid)
		}
	}
}
