package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"motty/internal/studio/document"
)

func TestST017DirectoryJunction(t *testing.T) {
	root := docDir(t)
	actual := filepath.Join(root, "actual")
	if err := os.Mkdir(actual, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "alias", "actual")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %s %v", out, err)
	}
	w, d := openWorkbench(t, DefaultLayout())
	path := filepath.Join(actual, "中文.go")
	writeFile(t, path, "source")
	openPointFile(t, w, d, path)
	typeString(t, d, "draft ")
	first := w.openDocument
	alias := filepath.Join(root, "alias", "中文.go")
	w.OpenPath(alias)
	waitFile(t, w, d)
	if w.openDocument != first || w.doc.Text() != "draft source" || len(w.entries) != 2 {
		t.Fatal("junction created a duplicate")
	}
	// Even a deleted target still belongs to its dirty open instance.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 'n')
	typeString(t, d, "other")
	if err := d.QueueSaveFile(alias, nil); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 's')
	waitFile(t, w, d)
	if w.doc.Path() != "" || !w.doc.Dirty() || !first.doc.Dirty() || w.writes.failure != document.ErrExists {
		t.Fatal("alias bypassed open-document reservation", w.files.status)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("destination recreated", err)
	}
}
