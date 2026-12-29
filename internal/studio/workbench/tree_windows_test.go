package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestST018JunctionLoopAndStaleFile(t *testing.T) {
	dir := docDir(t)
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "folder", "old.go"), "inside")
	writeFile(t, filepath.Join(dir, "old.go"), "outside folder")
	junction := func(name string) {
		t.Helper()
		cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", name, ".")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("junction unavailable: %s %v", out, err)
		}
	}
	junction("loop")
	w, d := openTree(t, dir)
	tree := w.folder.tree
	click(t, d, "loop")
	waitTree(t, w, d)
	if len(tree.rows) != 4 || tree.selected().Type.IsDir() || tree.selected().Type.IsRegular() {
		t.Fatal("junction followed", tree.selected(), w.files.status)
	}
	click(t, d, "folder")
	waitTree(t, w, d)
	if err := os.Rename(filepath.Join(dir, "folder"), filepath.Join(dir, "original")); err != nil {
		t.Fatal(err)
	}
	junction("folder")
	original := w.openDocument
	click(t, d, "old.go")
	waitFile(t, w, d)
	if w.openDocument != original || len(w.entries) != 1 {
		t.Fatal("stale row opened a different file via a junction")
	}
}
