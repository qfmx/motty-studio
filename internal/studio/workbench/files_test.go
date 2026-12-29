package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
)

func waitFile(t testing.TB, w *Workbench, d *app.Driver) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for w.files.busy || w.saving() || w.requested != "" {
		select {
		case <-d.Wakes():
			if err := d.Pump(); err != nil {
				t.Fatal(err)
			}
		case <-timeout:
			t.Fatalf("file operation did not finish: %s", w.files.status)
		}
	}
}

func writeFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func expectFile(t *testing.T, path, value string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != value {
		t.Fatalf("disk file = %q (%v); want %q", got, err, value)
	}
}

func pickOpen(t *testing.T, d *app.Driver, path string) {
	t.Helper()
	if err := d.QueueOpenFiles([]string{path}, nil); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 'o')
}

func TestOpenEditSaveAndReopenFromWorkbench(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	file := filepath.Join(t.TempDir(), "中文 source.go")
	writeFile(t, file, "\ufeffpackage main\r\n// 原始🙂\n")
	pickOpen(t, d, file)
	waitFile(t, w, d)
	assertFocus(t, d, "Go source")
	if got := w.doc.Text(); got != "package main\n// 原始🙂\n" || w.doc.Dirty() {
		t.Fatalf("open = %q, dirty = %v", got, w.doc.Dirty())
	}
	if err := d.Type("// 新增😀\r\n"); err != nil {
		t.Fatal(err)
	}
	if !w.doc.Dirty() {
		t.Fatal("new edit is not dirty")
	}
	shortcut(t, d, 's')
	waitFile(t, w, d)
	if w.doc.Dirty() || !strings.HasPrefix(w.files.status, "Saved ") {
		t.Fatalf("save did not establish new baseline: %s", w.files.status)
	}
	// The two original line endings tie; the default for inserted breaks is LF.
	expectFile(t, file, "\ufeff// 新增😀\npackage main\r\n// 原始🙂\n")
	edited, previous := w.doc.Text(), w.doc
	shortcut(t, d, 'w')
	pickOpen(t, d, file)
	waitFile(t, w, d)
	if w.doc == previous || w.doc.Dirty() || w.doc.Text() != edited {
		t.Fatalf("invalid reopened document: %q (%s)", w.doc.Text(), w.files.status)
	}
}

func TestConflictCompareAndSaveCopyFromWorkbench(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	dir := t.TempDir()
	original, copyPath := filepath.Join(dir, "file.go"), filepath.Join(dir, "file-copy.go")
	writeFile(t, original, "package main\n")
	pickOpen(t, d, original)
	waitFile(t, w, d)
	if err := d.Type("// unsaved 中文\n"); err != nil {
		t.Fatal(err)
	}
	edited := w.doc.Text()
	writeFile(t, original, "package external\n")
	shortcut(t, d, 's')
	waitFile(t, w, d)
	if !w.files.conflict || !w.doc.Dirty() || w.doc.Text() != edited {
		t.Fatalf("external edit was not handled as a conflict: %s", w.files.status)
	}
	expectFile(t, original, "package external\n")
	click(t, d, "Compare")
	waitFile(t, w, d)
	if !w.files.comparing || w.files.diff == nil || w.files.diff.Snapshot.Value != edited {
		t.Fatalf("comparison did not retain the local version: %s", w.files.status)
	}
	click(t, d, "Done")
	shortcut(t, d, 's')
	waitFile(t, w, d)
	if err := d.QueueSaveFile(copyPath, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Save Copy")
	waitFile(t, w, d)
	expectFile(t, original, "package external\n")
	expectFile(t, copyPath, edited)
	if filepath.Base(w.doc.Path()) != "file-copy.go" || w.doc.Dirty() {
		t.Fatalf("copy is not the clean active document: %s", w.files.status)
	}
}

func TestDirtyDiscardCancelAndSaveBeforeClose(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	if err := d.Type("// unsaved\n"); err != nil {
		t.Fatal(err)
	}
	local := w.doc.Text()
	shortcut(t, d, 'w')
	click(t, d, "Cancel")
	if w.doc.Text() != local || !w.doc.Dirty() {
		t.Fatal("cancel lost unsaved text")
	}
	closed := false
	w.RequestClose(func() { closed = true })
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	if closed || !w.files.confirm {
		t.Fatal("close did not ask before losing edits")
	}
	path := filepath.Join(t.TempDir(), "new.go")
	if err := d.QueueSaveFile(path, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Save and Continue")
	waitFile(t, w, d)
	if !closed || w.doc.Dirty() {
		t.Fatalf("save did not finish before closing: %s", w.files.status)
	}
	expectFile(t, path, local)
}

func TestReloadRequiresDiscardConfirmationAndRefreshesBaseline(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	path := filepath.Join(t.TempDir(), "reload.go")
	writeFile(t, path, "package main\n")
	pickOpen(t, d, path)
	waitFile(t, w, d)
	if err := d.Type("// local\n"); err != nil {
		t.Fatal(err)
	}
	local := w.doc.Text()
	writeFile(t, path, "package disk\n")
	shortcut(t, d, 's')
	waitFile(t, w, d)
	click(t, d, "Reload")
	click(t, d, "Cancel")
	if w.doc.Text() != local || !w.doc.Dirty() {
		t.Fatal("cancelling reload discarded the local document")
	}
	shortcut(t, d, 's')
	waitFile(t, w, d)
	click(t, d, "Reload")
	click(t, d, "Discard")
	waitFile(t, w, d)
	if w.doc.Text() != "package disk\n" || w.doc.Dirty() {
		t.Fatalf("reloading did not install a clean disk baseline: %s", w.files.status)
	}
	if err := d.Type("// fresh edit\n"); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 's')
	waitFile(t, w, d)
	expectFile(t, path, "// fresh edit\npackage disk\n")
}
