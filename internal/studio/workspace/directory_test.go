package workspace

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestST018ReadSingleLevel(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"folder-b", "folder-a"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"z.go", "a.go", filepath.Join("folder-b", "nested.go")} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Inspect(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.ReadDirectory(t.Context(), ".")
	if err != nil || len(files) != 4 {
		t.Fatal(files, err)
	}
	for i, name := range []string{"folder-a", "folder-b", "a.go", "z.go"} {
		if files[i].Name != name || files[i].Type.IsDir() != (i < 2) {
			t.Fatal(files)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.ReadDirectory(ctx, "."); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled scan", err)
	}
	for _, path := range []string{"..", dir, "", "folder-b" + string(filepath.Separator) + ".."} {
		if _, err := r.ReadDirectory(t.Context(), path); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal("invalid path accepted", path, err)
		}
	}
}

func TestST018RejectReplacedRoot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "project")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	r, err := Inspect(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadDirectory(t.Context(), "."); err == nil {
		t.Fatal("listed a different project with the same path")
	}
}

func TestST018LinkLoop(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(dir, filepath.Join(dir, "cycle")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	r, err := Inspect(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := r.ReadDirectory(t.Context(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Type.IsDir() || files[0].Type.IsRegular() {
		t.Fatal("link exposed as ordinary node", files)
	}
	if _, err := r.ReadDirectory(t.Context(), "cycle"); err == nil {
		t.Fatal("followed link cycle")
	}
}
