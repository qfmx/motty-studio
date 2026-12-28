package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectRoot(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Inspect(ctx, "."); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check: %v", err)
	}
	if _, err := Inspect(t.Context(), ""); err == nil {
		t.Fatal("empty selection opened working directory")
	}
	dir := t.TempDir()
	root, err := Inspect(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(root.Path()) || root.Name() != filepath.Base(dir) {
		t.Fatal(root.Path())
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	again, err := Inspect(t.Context(), dir)
	if err != nil || !root.Same(again) {
		t.Fatalf("a change in contents changed folder identity: %v", err)
	}
}

func TestInspectFolderAlias(t *testing.T) {
	dir := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	actual, err := Inspect(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := Inspect(t.Context(), alias)
	if err != nil {
		t.Fatal(err)
	}
	if !actual.Same(resolved) {
		t.Fatalf("alias resolved to %q, expected %q", resolved.Path(), actual.Path())
	}
}
