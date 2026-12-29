package workbench

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"motty/internal/studio/document"
)

func pumpUntil(t *testing.T, d *app.Driver, ready func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !ready() {
		select {
		case <-d.Wakes():
			if err := d.Pump(); err != nil {
				t.Fatal(err)
			}
		case <-deadline:
			t.Fatal("timed out waiting for file worker")
		}
	}
}

func TestST017DocumentListAndIdentity(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	root := docDir(t)
	a, b := filepath.Join(root, "中文 a", "main.go"), filepath.Join(root, "b", "main.go")
	for _, path := range []string{a, b} {
		if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, "package main\n")
		openPointFile(t, w, d, path)
		typeString(t, d, "// "+filepath.Base(filepath.Dir(path))+"\n")
	}
	second := w.openDocument
	click(t, d, "* main.go · 中文 a")
	assertFocus(t, d, "Go source")
	first := w.openDocument
	if first == second || !strings.HasPrefix(w.doc.Text(), "// 中文 a") {
		t.Fatal("mixed same-name sources")
	}
	t.Chdir(root)
	rel, err := filepath.Rel(root, a)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias.go")
	if err := os.Link(a, alias); err != nil {
		t.Fatal(err)
	}
	names := []string{rel, alias}
	if runtime.GOOS == "windows" {
		names = append(names, strings.ToUpper(a))
	}
	for _, path := range names {
		w.OpenPath(path)
		waitFile(t, w, d)
		if w.openDocument != first || !w.doc.Dirty() || len(w.entries) != 3 || !strings.HasPrefix(w.files.status, "Opened ") {
			t.Fatal("duplicate", path, w.files.status)
		}
	}
	shortcut(t, d, 'z')
	if w.doc.Dirty() || !second.doc.Dirty() || !strings.HasPrefix(second.doc.Text(), "// b") {
		t.Fatal("undo crossed documents")
	}
	shortcut(t, d, 'w')
	openPointFile(t, w, d, a)
	if w.docID == first.docID || w.doc.Dirty() {
		t.Fatal("reused closed document")
	}
	shortcut(t, d, 'n')
	typeString(t, d, "draft one")
	one := w.openDocument
	shortcut(t, d, 'n')
	typeString(t, d, "draft two")
	if one.docID == w.docID || one.doc.Text() != "draft one" || w.doc.Text() != "draft two" || w.files.confirm {
		t.Fatal("untitled documents replaced each other")
	}
}

func docDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestST017OutOfOrderAndCoalescedOpen(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	a, b := filepath.Join(docDir(t), "a.go"), filepath.Join(docDir(t), "b.go")
	writeFile(t, a, "old")
	writeFile(t, b, "b")
	var reads atomic.Int32
	blocked, release := make(chan struct{}), make(chan struct{})
	w.read = func(path string) (document.Opened, error) {
		opened, err := document.Open(path)
		if sameFilePath(path, a) && reads.Add(1) == 1 {
			close(blocked)
			<-release
		}
		return opened, err
	}
	w.OpenPath(a)
	w.OpenPath(a)
	pumpUntil(t, d, func() bool { return w.reading.done != nil })
	stale := w.reading.done
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("read not started")
	}
	alias := filepath.Join(filepath.Dir(a), "linked.go")
	if err := os.Link(a, alias); err != nil {
		t.Fatal(err)
	}
	w.OpenPath(alias)
	pumpUntil(t, d, func() bool { return w.lookup.done == nil })
	if stale != w.reading.done {
		t.Fatal("duplicate concurrent read")
	}
	openPointFile(t, w, d, b)
	writeFile(t, a, "new")
	openPointFile(t, w, d, a)
	shortcut(t, d, 'w')
	openPointFile(t, w, d, a)
	live := w.openDocument
	typeString(t, d, "draft ")
	close(release)
	select {
	case <-stale:
	case <-time.After(5 * time.Second):
		t.Fatal("late read missing")
	}
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 3 || w.openDocument != live || w.doc.Text() != "draft new" || !w.doc.Dirty() {
		t.Fatal("stale open replaced draft")
	}
	assertFocus(t, d, "Go source")
}

// Hold only the first write. The window thread and other writers must run.
func pauseSave(w *Workbench) chan struct{} {
	release := make(chan struct{})
	path := w.doc.Path()
	var first atomic.Bool
	w.files.write = func(draft document.Draft, target string) (document.Version, error) {
		if draft.Base.Path() == path && first.CompareAndSwap(false, true) {
			<-release
		}
		return draft.Save(target)
	}
	return release
}

func TestST017SaveWhileEditingAndSwitching(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	a, b := filepath.Join(docDir(t), "a.go"), filepath.Join(docDir(t), "b.go")
	writeFile(t, a, "\ufeffpackage a\r\n// tail\n")
	writeFile(t, b, "package b\n")
	openPointFile(t, w, d, b)
	second := w.openDocument
	openPointFile(t, w, d, a)
	first := w.openDocument
	for range 8 {
		typeString(t, d, "中")
	}
	rev := w.doc.Revision()
	release := pauseSave(w)
	shortcut(t, d, 's')
	typeString(t, d, "文")
	if rev != 8 || w.doc.Revision() != 9 || w.files.busy {
		t.Fatal("non-editable or incorrect revisions", rev, w.doc.Revision())
	}
	w.selectDocument(second)
	w.files.wake()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	typeString(t, d, "// b\n")
	shortcut(t, d, 's')
	pumpUntil(t, d, func() bool { return second.writes.done == nil })
	expectFile(t, b, "// b\npackage b\n")
	close(release)
	waitFile(t, w, d)
	prefix := "\ufeff" + strings.Repeat("中", 8)
	expectFile(t, a, prefix+"package a\r\n// tail\n")
	if w.openDocument != second || w.doc.Dirty() || !first.doc.Dirty() || first.doc.Base().Check() != nil || first.doc.Revision() != 9 {
		t.Fatal("write settled on wrong source or revision")
	}
	assertFocus(t, d, "Go source")
	w.selectDocument(first)
	w.files.wake()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 'z')
	if w.doc.Dirty() {
		t.Fatal("undo failed to reach delayed save point")
	}
	typeString(t, d, "九")
	shortcut(t, d, 's')
	waitFile(t, w, d)
	expectFile(t, a, prefix+"九package a\r\n// tail\n")
	if first.doc.Dirty() || w.files.conflict {
		t.Fatal("next write did not use new disk baseline")
	}
}

func TestST017QueuedSaveAndCloseBarrier(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	path := filepath.Join(docDir(t), "file.go")
	writeFile(t, path, "base")
	openPointFile(t, w, d, path)
	release := pauseSave(w)
	typeString(t, d, "1")
	shortcut(t, d, 's')
	typeString(t, d, "2")
	shortcut(t, d, 's')
	shortcut(t, d, 's')
	closed := false
	w.RequestClose(func() { closed = true })
	if closed || w.files.confirm {
		t.Fatal("close did not wait for writes")
	}
	typeString(t, d, "3")
	close(release)
	waitFile(t, w, d)
	expectFile(t, path, "12base")
	if closed || w.writes.sequence != 2 || w.doc.Text() != "123base" || !w.doc.Dirty() || w.files.batch != nil {
		t.Fatal("new edit was discarded or repeated save not coalesced", w.files.status)
	}
	release = pauseSave(w)
	shortcut(t, d, 's')
	w.RequestClose(func() { closed = true })
	close(release)
	waitFile(t, w, d)
	if !closed || w.doc.Dirty() {
		t.Fatal("close not resumed")
	}
	expectFile(t, path, "123base")
}

func TestST017SaveAsReservationAndFailure(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	path := filepath.Join(docDir(t), "same.go")
	shortcut(t, d, 'n')
	typeString(t, d, "first")
	first := w.openDocument
	release := pauseSave(w)
	if err := d.QueueSaveFile(path, nil); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 's')
	shortcut(t, d, 'n')
	typeString(t, d, "second")
	if err := d.QueueSaveFile(path, nil); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 's')
	if first.doc.Path() != "" || w.writes.done != nil || !strings.Contains(w.files.status, "reserved") {
		t.Fatal("destination not reserved", w.files.status)
	}
	close(release)
	waitFile(t, w, d)
	if w.doc.Path() != "" || !w.doc.Dirty() || first.doc.Dirty() || first.doc.Path() != path {
		t.Fatal("target assigned to wrong document")
	}
	expectFile(t, path, "first")
	if err := d.QueueSaveFile("", app.ErrCanceled); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 'w')
	click(t, d, "Save and Continue")
	if w.files.batch != nil || !w.doc.Dirty() || w.doc.Text() != "second" {
		t.Fatal("canceling picker discarded edits")
	}
	w.selectDocument(first)
	w.files.wake()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	typeString(t, d, "!")
	for _, failure := range []error{os.ErrPermission, errors.New("disk full")} {
		w.files.write = func(document.Draft, string) (document.Version, error) { return document.Version{}, failure }
		shortcut(t, d, 'w')
		click(t, d, "Save and Continue")
		waitFile(t, w, d)
		if w.openDocument != first || !w.doc.Dirty() || !strings.Contains(w.files.status, failure.Error()) {
			t.Fatal("failed save lost draft", w.files.status)
		}
		expectFile(t, path, "first")
	}
}

func TestST017ProjectSwitchPartialFailure(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	root, next := docDir(t), docDir(t)
	pickFolder(t, w, d, "Open Folder", root)
	current := requireProject(t, w, root)
	var entries []*openDocument
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		path := filepath.Join(root, name)
		writeFile(t, path, "old")
		openPointFile(t, w, d, path)
		typeString(t, d, "draft ")
		entries = append(entries, w.openDocument)
	}
	a, b, c := entries[0], entries[1], entries[2]
	info, err := os.Stat(b.doc.Path())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, b.doc.Path(), "ext")
	if err := os.Chtimes(b.doc.Path(), info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	pickFolder(t, w, d, "Switch Folder", next)
	click(t, d, "Save and Continue")
	click(t, d, "Save and Continue")
	click(t, d, "Discard")
	waitFile(t, w, d)
	if w.folder.current != current || !w.files.conflict || a.doc.Dirty() || !b.doc.Dirty() || !c.doc.Dirty() || c.doc.Text() != "draft old" || w.openDocument != c {
		t.Fatal("partial failure discarded edits or changed project", w.files.status)
	}
	expectFile(t, a.doc.Path(), "draft old")
	expectFile(t, b.doc.Path(), "ext")
	expectFile(t, c.doc.Path(), "old")
	copyPath := filepath.Join(root, "b-copy.go")
	if err := d.QueueSaveFile(copyPath, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Save Copy")
	waitFile(t, w, d)
	expectFile(t, copyPath, "draft old")
	if w.openDocument != c || b.doc.Dirty() || b.doc.Path() != copyPath {
		t.Fatal("conflict action targeted the selected document")
	}
	pickFolder(t, w, d, "Switch Folder", next)
	click(t, d, "Save and Continue")
	waitFile(t, w, d)
	requireProject(t, w, next)
	if a.writes.sequence != 1 || b.writes.sequence != 2 || c.writes.sequence != 1 || len(w.entries) != 1 {
		t.Fatal("retry duplicated a write or retained project entries")
	}
	expectFile(t, c.doc.Path(), "draft old")
}

func TestST017SaveAllCloseAllAndCancel(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	dir := docDir(t)
	for _, name := range []string{"a.go", "b.go"} {
		path := filepath.Join(dir, name)
		writeFile(t, path, "old")
		openPointFile(t, w, d, path)
		typeString(t, d, "draft ")
	}
	first, second := w.entries[1], w.entries[2]
	click(t, d, "File")
	click(t, d, "Close All")
	click(t, d, "Discard")
	click(t, d, "Cancel")
	if len(w.entries) != 3 || !first.doc.Dirty() || !second.doc.Dirty() {
		t.Fatal("premature discard")
	}
	click(t, d, "File")
	click(t, d, "Save All")
	waitFile(t, w, d)
	for _, e := range []*openDocument{first, second} {
		if e.doc.Dirty() || e.writes.sequence != 1 {
			t.Fatal("document skipped or saved twice", w.files.status)
		}
		expectFile(t, e.doc.Path(), "draft old")
	}
	click(t, d, "File")
	click(t, d, "Close All")
	if len(w.entries) != 1 || w.doc.Path() != "" || w.doc.Text() != "" || w.doc.Dirty() {
		t.Fatal("close all did not clear the list")
	}
}

func TestST017EditAfterCloseConfirmation(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	path := filepath.Join(docDir(t), "confirmed.go")
	writeFile(t, path, "base")
	openPointFile(t, w, d, path)
	original := w.openDocument
	typeString(t, d, "saved ")
	release := pauseSave(w)
	shortcut(t, d, 'w')
	click(t, d, "Save and Continue")
	shortcut(t, d, '2')
	typeString(t, d, "later ")
	close(release)
	waitFile(t, w, d)
	expectFile(t, path, "saved base")
	if w.openDocument != original || !w.doc.Dirty() || w.doc.Text() != "saved later base" || w.files.batch != nil {
		t.Fatal("confirmation applied to a later edit", w.files.status)
	}
}

func TestST017BackgroundBreakpointSave(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	dir := docDir(t)
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	for _, path := range []string{b, a} {
		writeFile(t, path, "package main\nfunc f(){}\n")
		openPointFile(t, w, d, path)
		breakAt(t, w, d, "func f")
		if err := d.SelectText(0, 0); err != nil {
			t.Fatal(err)
		}
		typeString(t, d, "// draft\n")
	}
	release := pauseSave(w)
	shortcut(t, d, 's')
	typeString(t, d, "// later\n")
	w.OpenPath(b)
	pumpUntil(t, d, func() bool { return w.requested == "" })
	close(release)
	waitFile(t, w, d)
	if w.doc.Path() != b || w.doc.Breakpoints()[0].Line != 3 {
		t.Fatal("background save moved active markers")
	}
	for path, want := range map[string]int{a: 3, b: 2} {
		saved := w.points.saved[sourceKey(path)]
		if saved == nil || len(saved.points) != 1 || saved.points[0].spec.Line != want {
			t.Fatal("bad saved projection", path, saved)
		}
	}
	openPointFile(t, w, d, a)
	if w.doc.Breakpoints()[0].Line != 4 {
		t.Fatal("lost post-save marker edit")
	}
	shortcut(t, d, 'z')
	if w.doc.Dirty() || w.doc.Breakpoints()[0].Line != 3 {
		t.Fatal("undo did not recover saved projection")
	}
}
