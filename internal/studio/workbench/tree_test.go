package workbench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"motty/internal/studio/workspace"
)

func waitTree(t *testing.T, w *Workbench, d *app.Driver) {
	t.Helper()
	pumpUntil(t, d, func() bool { return len(w.folder.tree.jobs) == 0 })
}

func openTree(t *testing.T, dir string) (*Workbench, *app.Driver) {
	t.Helper()
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	pickFolder(t, w, d, "Open Folder", dir)
	waitTree(t, w, d)
	if err := w.folder.tree.root.err; err != nil {
		t.Fatal(err)
	}
	return w, d
}

// A branch's disclosure and row share their accessible name. The row,
// not the disclosure, owns arrow-key navigation.
func assertTreeFocus(t *testing.T, w *Workbench, d *app.Driver, name string) {
	t.Helper()
	tree := w.folder.tree
	if tree.selected().Name != name || d.Snapshot().Focused != tree.view.RowID(tree.view.Selected()) {
		t.Fatalf("want row %s; selected %s, focus %v, row %v", name, tree.selected().Name, d.Snapshot().Focused, tree.view.RowID(tree.view.Selected()))
	}
}

func TestST018TreeKeyboardAndDocuments(t *testing.T) {
	root := docDir(t)
	dir := filepath.Join(root, "源码 files")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "main.go")
	writeFile(t, path, "package main\n")
	writeFile(t, filepath.Join(root, "a.go"), "package a\n")
	w, d := openTree(t, root)
	tree := w.folder.tree
	if len(tree.rows) != 3 || tree.rows[1].Name != "源码 files" || tree.rows[2].Name != "a.go" || tree.rows[1].children != nil {
		t.Fatal("expected one directory-first level", w.files.status)
	}
	key := func(k gfx.Key) {
		t.Helper()
		if err := d.Key(k, 0); err != nil {
			t.Fatal(err)
		}
	}
	shortcut(t, d, '1')
	assertTreeFocus(t, w, d, filepath.Base(root))
	key(gfx.KeyRight)
	assertTreeFocus(t, w, d, "源码 files")
	key(gfx.KeyRight)
	waitTree(t, w, d)
	if len(tree.rows) != 4 {
		t.Fatal("Right did not open directory", w.files.status)
	}
	key(gfx.KeyRight)
	assertTreeFocus(t, w, d, "main.go")
	key(gfx.KeyEnter)
	waitFile(t, w, d)
	assertFocus(t, d, "Go source")
	if w.doc.Path() != path || w.folder.current.Trusted() {
		t.Fatal("restricted open failed", w.doc.Path(), w.files.status)
	}
	typeString(t, d, "// draft\n")
	original := w.openDocument
	click(t, d, "Copy Relative Path")
	if got := d.Clipboard(); got != "源码 files/main.go" {
		t.Fatal("copied", got)
	}
	click(t, d, "a.go")
	waitFile(t, w, d)
	if w.openDocument == original || !original.doc.Dirty() {
		t.Fatal("switch lost draft")
	}
	click(t, d, "main.go")
	waitFile(t, w, d)
	if w.openDocument != original || w.doc.Text() != "// draft\npackage main\n" {
		t.Fatal("did not reuse ST-017 instance")
	}
	shortcut(t, d, '1')
	key(gfx.KeyLeft)
	key(gfx.KeyLeft)
	if len(tree.rows) != 3 {
		t.Fatal("Left did not collapse")
	}
	click(t, d, "Locate Current File")
	waitTree(t, w, d)
	assertTreeFocus(t, w, d, "main.go")
	if tree.selected().relative != filepath.Join("源码 files", "main.go") {
		t.Fatal("did not locate nested file")
	}
	writeFile(t, filepath.Join(dir, "added.go"), "package main\n")
	click(t, d, "Refresh Folder")
	waitTree(t, w, d)
	requireHit(t, d, "added.go")
	if w.openDocument != original || !w.doc.Dirty() {
		t.Fatal("refresh touched document")
	}
	shortcut(t, d, 's')
	waitFile(t, w, d)
	expectFile(t, path, "// draft\npackage main\n")
}

func TestST018CancelRetryAndProjectSwitch(t *testing.T) {
	root := docDir(t)
	if err := os.Mkdir(filepath.Join(root, "slow"), 0700); err != nil {
		t.Fatal(err)
	}
	w, d := openTree(t, root)
	tree := w.folder.tree
	slow := tree.rows[1]
	// Emulate an OS read that finishes only after cancellation. Both the
	// subtree and the project boundary must detach the old mailbox.
	cancelDuringRead := func(cancel func()) {
		t.Helper()
		release, canceled := make(chan struct{}), make(chan struct{})
		tree.list = func(ctx context.Context, _ string) ([]workspace.Entry, error) {
			<-ctx.Done()
			close(canceled)
			<-release
			return []workspace.Entry{{Name: "late.go"}}, nil
		}
		click(t, d, "slow")
		stale := tree.jobs[slow].done
		cancel()
		select {
		case <-canceled:
		case <-time.After(3 * time.Second):
			t.Fatal("scan not canceled")
		}
		close(release)
		select {
		case <-stale:
		case <-time.After(3 * time.Second):
			t.Fatal("scan never finished")
		}
	}
	cancelDuringRead(func() { click(t, d, "slow") })
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	if slow.expanded || len(tree.rows) != 2 || len(tree.jobs) != 0 {
		t.Fatal("late result reopened folder")
	}
	tree.list = func(context.Context, string) ([]workspace.Entry, error) { return nil, os.ErrPermission }
	click(t, d, "slow")
	waitTree(t, w, d)
	if slow.expanded || !errors.Is(slow.err, os.ErrPermission) {
		t.Fatal("missing retry state")
	}
	tree.list = w.folder.current.Root().ReadDirectory
	click(t, d, "slow")
	waitTree(t, w, d)
	if !slow.expanded || slow.err != nil {
		t.Fatal("retry failed")
	}
	click(t, d, "slow")
	next := docDir(t)
	cancelDuringRead(func() { pickFolder(t, w, d, "Switch Folder", next) })
	waitTree(t, w, d)
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	if w.folder.tree == tree || len(w.folder.tree.rows) != 1 || w.folder.tree.root.Name != filepath.Base(next) {
		t.Fatal("old results leaked into new project")
	}
}

func TestST018VirtualTree(t *testing.T) {
	root := docDir(t)
	w, d := openTree(t, root)
	tree := w.folder.tree
	const count = 10000
	items := make([]workspace.Entry, count)
	for i := range items {
		items[i].Name = fmt.Sprintf("file-%05d.go", i)
	}
	tree.list = func(context.Context, string) ([]workspace.Entry, error) { return items, nil }
	click(t, d, "Refresh Folder")
	waitTree(t, w, d)
	first, last := tree.view.Visible()
	if len(tree.rows) != count+1 || last-first > 40 || len(d.Snapshot().Hits) > 200 {
		t.Fatal("not virtualized", first, last, len(d.Snapshot().Hits))
	}
	shortcut(t, d, '1')
	if err := d.Key(gfx.KeyEnd, 0); err != nil {
		t.Fatal(err)
	}
	assertTreeFocus(t, w, d, items[count-1].Name)
	click(t, d, "Copy Relative Path")
	if d.Clipboard() != items[count-1].Name {
		t.Fatal("keyboard selection not copied", d.Clipboard())
	}
	if err := d.Resize(MinWidth, MinHeight); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, '1')
	if err := d.Key(gfx.KeyHome, 0); err != nil {
		t.Fatal(err)
	}
	assertTreeFocus(t, w, d, filepath.Base(root))
	// A locate from the opposite end must reveal a row the UI has not
	// declared in this viewport, even at the minimum panel width.
	path := filepath.Join(root, items[count-1].Name)
	writeFile(t, path, "package main\n")
	openPointFile(t, w, d, path)
	click(t, d, "Locate Current File")
	assertTreeFocus(t, w, d, items[count-1].Name)
	requireHit(t, d, items[count-1].Name)
	for _, label := range []string{"Refresh Folder", "Locate Current File", "Copy Relative Path", "Switch Folder", "Close Project"} {
		h := requireHit(t, d, label)
		panel := requireHit(t, d, "Project panel").Bounds
		if h.Bounds.X < panel.X || h.Bounds.X+h.Bounds.Width > panel.X+panel.Width {
			t.Fatal("clipped at minimum width", label)
		}
	}
}

func TestST018RealDirectory10K(t *testing.T) {
	if os.Getenv("STUDIO_TEST_TREE_10K") != "1" {
		t.Skip("set STUDIO_TEST_TREE_10K=1 to create a 10,000-file project")
	}
	dir := docDir(t)
	for i := range 10000 {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("entry-%05d.txt", i)), "")
	}
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	for _, phase := range []string{"first open", "refresh"} {
		start := time.Now()
		if phase == "first open" {
			pickFolder(t, w, d, "Open Folder", dir)
		} else {
			click(t, d, "Refresh Folder")
		}
		waitTree(t, w, d)
		requireHit(t, d, "entry-00000.txt")
		if len(w.folder.tree.rows) != 10001 {
			t.Fatal(w.files.status, len(w.folder.tree.rows))
		}
		t.Logf("%s to first viewport: %v", phase, time.Since(start))
	}
	click(t, d, "Refresh Folder")
	click(t, d, filepath.Base(dir))
	if len(w.folder.tree.jobs) > 0 || len(w.folder.tree.rows) != 1 {
		t.Fatal("cancel failed")
	}
}

func TestST018LocateNewAndOutside(t *testing.T) {
	root := docDir(t)
	w, d := openTree(t, root)
	path := filepath.Join(root, "new.go")
	if err := d.QueueSaveFile(path, nil); err != nil {
		t.Fatal(err)
	}
	typeString(t, d, "package main\n")
	shortcut(t, d, 's')
	waitFile(t, w, d)
	click(t, d, "Locate Current File")
	waitTree(t, w, d)
	assertTreeFocus(t, w, d, "new.go")
	other := filepath.Join(docDir(t), "new.go")
	writeFile(t, other, "package other\n")
	openPointFile(t, w, d, other)
	click(t, d, "Locate Current File")
	if !strings.Contains(w.files.status, "not a file in this project") || w.doc.Path() != other {
		t.Fatal(w.files.status)
	}
}
