package workbench

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

func tabProject(t *testing.T) (*Workbench, *app.Driver) {
	t.Helper()
	root := docDir(t)
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		writeFile(t, filepath.Join(root, name), "package main\n")
	}
	return openTree(t, root)
}

func TestST019PreviewAndPin(t *testing.T) {
	w, d := tabProject(t)
	click(t, d, "a.go")
	waitFile(t, w, d)
	first := w.openDocument
	if w.tabs.preview != first.docID || len(w.entries) != 2 {
		t.Fatal("single click not a preview", w.tabs.preview, w.docID)
	}
	click(t, d, "b.go")
	waitFile(t, w, d)
	if w.doc.Name() != "b.go" || len(w.entries) != 2 || slices.Contains(w.entries, first) || w.tabs.preview != w.docID {
		t.Fatal("preview did not replace clean tab")
	}
	if err := d.DoubleClick(center(requireHit(t, d, "Tab b.go").Bounds)); err != nil {
		t.Fatal(err)
	}
	if w.tabs.preview != 0 {
		t.Fatal("tab double-click did not keep open")
	}
	click(t, d, "a.go")
	waitFile(t, w, d)
	a := w.openDocument
	typeString(t, d, "// draft\n")
	if w.tabs.preview != 0 || !a.doc.Dirty() {
		t.Fatal("edit did not pin")
	}
	click(t, d, "c.go")
	waitFile(t, w, d)
	if len(w.entries) != 4 || !slices.Contains(w.entries, a) || w.files.confirm {
		t.Fatal("draft replaced")
	}
	click(t, d, "Tab a.go")
	assertFocus(t, d, "Go source")
	if w.openDocument != a || w.doc.Text() != "// draft\npackage main\n" {
		t.Fatal("draft switched to wrong instance")
	}
	click(t, d, "Tab c.go")
	click(t, d, "Tab Actions")
	click(t, d, "Keep Open")
	if w.tabs.preview != 0 {
		t.Fatal("Keep Open failed")
	}
}

func TestST019TreeDoubleClickAndFailedRead(t *testing.T) {
	w, d := tabProject(t)
	if err := d.DoubleClick(center(requireHit(t, d, "a.go").Bounds)); err != nil {
		t.Fatal(err)
	}
	waitFile(t, w, d)
	if w.tabs.preview != 0 || w.doc.Name() != "a.go" || len(w.entries) != 2 {
		t.Fatal("pending double click lost")
	}
	click(t, d, "b.go")
	waitFile(t, w, d)
	current := w.openDocument
	if err := os.Remove(filepath.Join(w.projectPath(), "c.go")); err != nil {
		t.Fatal(err)
	}
	click(t, d, "c.go")
	waitFile(t, w, d)
	if w.openDocument != current || w.tabs.preview != current.docID || len(w.entries) != 3 || !strings.Contains(w.files.status, "failed") {
		t.Fatal("failed read evicted preview", w.files.status)
	}
	pickOpen(t, d, current.doc.Path())
	waitFile(t, w, d)
	if w.openDocument != current || w.tabs.preview != 0 {
		t.Fatal("explicit open must promote preview")
	}
}

func TestST019DragHistoryAndInactiveClose(t *testing.T) {
	w, d := tabProject(t)
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		openPointFile(t, w, d, filepath.Join(w.projectPath(), name))
	}
	a, b, c := w.entries[1], w.entries[2], w.entries[3]
	click(t, d, "Back")
	if w.openDocument != b {
		t.Fatal("back")
	}
	typeString(t, d, "// b\n")
	x, y := center(requireHit(t, d, "Tab a.go").Bounds)
	tx, ty := center(requireHit(t, d, "Tab c.go").Bounds)
	if err := d.Press(x, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := d.Move(tx, ty); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Release(tx, ty, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if w.entries[1] != a {
		t.Fatal("canceled drag reordered tabs")
	}
	drag(t, d, "Tab a.go", tx-x, ty-y)
	if !slices.Equal(w.entries[1:], []*openDocument{b, c, a}) || w.openDocument != b {
		t.Fatal("drop did not preserve active instance and reorder", w.tabs.history, w.tabs.hits)
	}
	click(t, d, "Forward")
	if w.openDocument != c {
		t.Fatal("forward used stale index")
	}
	click(t, d, "Close tab b.go")
	click(t, d, "Cancel")
	if w.openDocument != c || !b.doc.Dirty() || len(w.entries) != 4 {
		t.Fatal("inactive close canceled incorrectly")
	}
	click(t, d, "Close tab b.go")
	click(t, d, "Save and Continue")
	waitFile(t, w, d)
	expectFile(t, b.doc.Path(), "// b\npackage main\n")
	if w.openDocument != c || slices.Contains(w.entries, b) || slices.Contains(w.tabs.history, b.docID) {
		t.Fatal("closed tab still active or in history")
	}
	click(t, d, "Back")
	if w.openDocument != a {
		t.Fatal("did not skip closed tab")
	}
	click(t, d, "New Tab")
	if w.commandEnabled("tabForward") {
		t.Fatal("new visit did not truncate forward branch")
	}
}

func TestST019CloseOthersReopenAndReset(t *testing.T) {
	w, d := tabProject(t)
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		openPointFile(t, w, d, filepath.Join(w.projectPath(), name))
		typeString(t, d, "// "+name+"\n")
	}
	a, b, c := w.entries[1], w.entries[2], w.entries[3]
	click(t, d, "Tab Actions")
	click(t, d, "Close Other Tabs")
	click(t, d, "Discard")
	click(t, d, "Cancel")
	if len(w.entries) != 4 || !a.doc.Dirty() || !b.doc.Dirty() || len(w.tabs.closed) != 0 {
		t.Fatal("cancel discarded draft or changed history")
	}
	click(t, d, "Tab Actions")
	click(t, d, "Close Other Tabs")
	click(t, d, "Discard")
	click(t, d, "Save and Continue")
	waitFile(t, w, d)
	if len(w.entries) != 1 || w.openDocument != c || !w.doc.Dirty() || len(w.tabs.closed) != 2 {
		t.Fatal("close others targeted the wrong documents")
	}
	if handled, err := d.ShortcutChord(ui.Primary|ui.Shift, 't'); err != nil || !handled {
		t.Fatal(err, handled)
	}
	waitFile(t, w, d)
	if w.doc.Path() != b.doc.Path() || w.docID == b.docID || w.doc.Text() != b.doc.Text() || w.doc.Dirty() {
		t.Fatal("reopen did not load a fresh saved copy", w.files.status)
	}
	click(t, d, "Tab Actions")
	click(t, d, "Reopen Closed Tab")
	waitFile(t, w, d)
	if w.doc.Path() != a.doc.Path() || w.doc.Text() != "package main\n" || !c.doc.Dirty() {
		t.Fatal("reopen resurrected discarded edits")
	}
	shortcut(t, d, 'w')
	pickFolder(t, w, d, "Switch Folder", docDir(t))
	click(t, d, "Discard")
	waitFile(t, w, d)
	if w.commandEnabled("reopenTab") || w.commandEnabled("tabBack") || w.tabs.preview != 0 {
		t.Fatal("old project history leaked")
	}
}

func TestST019SameNameSelectionScrollAndUndo(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	root := docDir(t)
	text := "package main\n" + strings.Repeat("// 你好 world\n", 300)
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(root, name, "src")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "main.go")
		writeFile(t, path, text)
		openPointFile(t, w, d, path)
		typeString(t, d, "// "+name+"\n")
	}
	click(t, d, "Tab main.go · one/src")
	if err := d.SelectText(1, 5); err != nil {
		t.Fatal(err)
	}
	point, initial := editorPoint(t, d)
	if err := d.Scroll(gfx.ScrollEvent{X: point.X, Y: point.Y, Precise: true, DeltaY: 245}); err != nil {
		t.Fatal(err)
	}
	_, offset := editorPoint(t, d)
	if offset == initial {
		t.Fatal("not scrolled")
	}
	click(t, d, "Tab main.go · two/src")
	if _, other := editorPoint(t, d); other == offset {
		t.Fatal("shared scroll offset")
	}
	if err := d.SelectText(7, 9); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Tab main.go · one/src")
	if _, restored := editorPoint(t, d); restored != offset || d.Snapshot().Editor.Selection != [2]int{1, 5} {
		t.Fatal("lost viewport or selection", restored, offset, d.Snapshot().Editor.Selection)
	}
	shortcut(t, d, 'z')
	if w.doc.Text() != text || w.doc.Dirty() {
		t.Fatal("undo not local")
	}
	click(t, d, "Tab main.go · two/src")
	if w.doc.Text() != "// two\n"+text || d.Snapshot().Editor.Selection != [2]int{7, 9} {
		t.Fatal("other view disturbed")
	}
}

func TestST019OverflowAndHistoryBounds(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	if err := d.Resize(MinWidth, MinHeight); err != nil {
		t.Fatal(err)
	}
	root := docDir(t)
	for i := range 12 {
		path := filepath.Join(root, fmt.Sprintf("file-%02d.go", i))
		writeFile(t, path, "package main\n")
		openPointFile(t, w, d, path)
	}
	requireHit(t, d, "Tab file-11.go")
	for range 11 {
		click(t, d, "Back")
	}
	requireHit(t, d, "Tab file-00.go")
	if w.doc.Name() != "file-00.go" {
		t.Fatal("overflow navigation failed")
	}
}

func TestST019ConflictStopsCloseOthers(t *testing.T) {
	w, d := tabProject(t)
	for _, name := range []string{"a.go", "b.go", "c.go"} {
		openPointFile(t, w, d, filepath.Join(w.projectPath(), name))
		typeString(t, d, "// draft\n")
	}
	a, b, c := w.entries[1], w.entries[2], w.entries[3]
	writeFile(t, b.doc.Path(), "package external\n")
	click(t, d, "Tab Actions")
	click(t, d, "Close Other Tabs")
	click(t, d, "Discard")
	click(t, d, "Save and Continue")
	waitFile(t, w, d)
	if !w.files.conflict || len(w.entries) != 4 || len(w.tabs.closed) != 0 || w.openDocument != c || !a.doc.Dirty() || !b.doc.Dirty() || !c.doc.Dirty() {
		t.Fatal("conflict committed partial closure")
	}
	click(t, d, "Keep Editing")
	expectFile(t, b.doc.Path(), "package external\n")
	click(t, d, "Tab a.go")
	if w.openDocument != a || w.doc.Text() != "// draft\npackage main\n" {
		t.Fatal("draft gone after conflict")
	}
}

func TestST019EditAfterPreviewRequest(t *testing.T) {
	w, d := tabProject(t)
	click(t, d, "a.go")
	waitFile(t, w, d)
	a := w.openDocument
	// Don't pump the next read until the source edit has been committed.
	w.openTreePath("b.go", true)
	typeString(t, d, "// while loading\n")
	waitFile(t, w, d)
	if w.doc.Name() != "b.go" || w.tabs.preview != w.docID || !a.doc.Dirty() || !slices.Contains(w.entries, a) {
		t.Fatal("late read removed the edited preview")
	}
	click(t, d, "Tab a.go")
	shortcut(t, d, 'z')
	click(t, d, "c.go")
	waitFile(t, w, d)
	if a.doc.Dirty() || !slices.Contains(w.entries, a) || len(w.entries) != 3 {
		t.Fatal("undo turned a permanent tab back into a preview")
	}
}

func TestST019HundredTabs(t *testing.T) {
	if os.Getenv("STUDIO_TEST_TABS_100") != "1" {
		t.Skip("set STUDIO_TEST_TABS_100=1 for three rounds with 100 files")
	}
	w, d := openWorkbench(t, DefaultLayout())
	root := docDir(t)
	for round := range 3 {
		for i := range 100 {
			path := filepath.Join(root, fmt.Sprintf("source-%03d.go", i))
			if round == 0 {
				writeFile(t, path, "package main\n")
			}
			openPointFile(t, w, d, path)
		}
		requireHit(t, d, "Tab source-099.go")
		if len(w.entries) != 101 || len(w.tabs.closed) != 0 {
			t.Fatal("tab or reopen count", len(w.entries), len(w.tabs.closed))
		}
		click(t, d, "Tab Actions")
		click(t, d, "Close All Tabs")
		if len(w.entries) != 1 || len(w.tabs.history) != 1 || len(w.tabs.closed) != 32 || len(w.tabs.hits) != 1 || len(w.tabs.titles) != 1 {
			t.Fatal("stale entries or unbounded history", round, w.tabs.history, len(w.tabs.closed))
		}
	}
}
