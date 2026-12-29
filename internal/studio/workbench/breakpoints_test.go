package workbench

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"motty/internal/studio/dap"
	"motty/internal/studio/editor"
)

func openPointFile(t *testing.T, w *Workbench, d *app.Driver, path string) {
	t.Helper()
	w.OpenPath(path)
	waitFile(t, w, d)
	if !sameFilePath(w.doc.Path(), path) {
		t.Fatalf("open %s: %s; active=%s", path, w.files.status, w.doc.Path())
	}
}

func TestBreakpointPanelAcrossFiles(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(dir, "a", "shared.go"), filepath.Join(dir, "b", "shared.go")
	for _, path := range []string{a, b} {
		if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, "package main\nfunc f(){\n println(1)\n}\n")
		openPointFile(t, w, d, path)
		breakAt(t, w, d, "println")
	}
	if w.points.count != 2 || len(w.points.files) != 2 {
		t.Fatal(w.points)
	}
	original := w.doc.Breakpoints()[0].ID
	click(t, d, "Debug")
	click(t, d, "Breakpoints")
	click(t, d, "Disable All")
	if w.doc.Breakpoints()[0].State != editor.BreakpointDisabled || w.doc.Dirty() {
		t.Fatal(w.doc.Breakpoints())
	}
	click(t, d, "Enable File")
	if w.doc.Breakpoints()[0].State != editor.BreakpointDisabled {
		t.Fatal("other file enabled")
	}
	click(t, d, "Line 3")
	waitFile(t, w, d)
	if w.doc.Path() != a || w.doc.Breakpoints()[0].State != editor.BreakpointPending || w.doc.Breakpoints()[0].ID == original {
		t.Fatal(w.doc.Path(), w.doc.Breakpoints())
	}
	click(t, d, "Edit")
	click(t, d, "Source line")
	if err := d.SelectText(0, 1); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("2"); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Apply Line")
	if w.doc.Breakpoints()[0].Line != 2 {
		t.Fatal(w.doc.Breakpoints())
	}
	click(t, d, "Search breakpoints")
	if err := d.Type("Line 3"); err != nil {
		t.Fatal(err)
	}
	if _, ok := hit(d, "Line 2"); ok {
		t.Fatal("search did not filter")
	}
	click(t, d, "Enable")
	click(t, d, "Line 3")
	waitFile(t, w, d)
	if w.doc.Path() != b || w.doc.Breakpoints()[0].ID != original || w.doc.Breakpoints()[0].State != editor.BreakpointPending {
		t.Fatal(w.doc.Breakpoints())
	}
	click(t, d, "Clear All")
	click(t, d, "Cancel")
	if w.points.count != 2 {
		t.Fatal("cancel deleted definitions")
	}
	click(t, d, "Clear File")
	click(t, d, "Remove Breakpoints")
	if w.points.count != 1 || len(w.doc.Breakpoints()) != 0 {
		t.Fatal(w.points)
	}
	click(t, d, "Clear All")
	click(t, d, "Remove Breakpoints")
	if w.points.count != 0 {
		t.Fatal(w.points)
	}
}

func TestBreakpointMoveSaveDiscardAndSaveAs(t *testing.T) {
	w, d := openDelveFixture(t, filepath.Join(t.TempDir(), "missing"))
	main := w.doc.Path()
	other := filepath.Join(filepath.Dir(main), "other.go")
	writeFile(t, other, "package main\n")
	breakAt(t, w, d, "result :=")
	id := w.doc.Breakpoints()[0].ID
	insert := func() {
		t.Helper()
		shortcut(t, d, '2')
		if err := d.SelectText(0, 0); err != nil {
			t.Fatal(err)
		}
		if err := d.Type("// move\n"); err != nil {
			t.Fatal(err)
		}
	}
	check := func(line int) {
		t.Helper()
		points := w.doc.Breakpoints()
		if len(points) != 1 || points[0].ID != id || points[0].Line != line {
			t.Fatalf("want line %d, got %+v", line, points)
		}
	}
	insert()
	check(7)
	click(t, d, "Undo")
	check(6)
	insert()
	shortcut(t, d, 'w')
	click(t, d, "Discard")
	pickOpen(t, d, other)
	waitFile(t, w, d)
	openPointFile(t, w, d, main)
	check(6)
	insert()
	shortcut(t, d, 's')
	waitFile(t, w, d)
	check(7)
	openPointFile(t, w, d, other)
	openPointFile(t, w, d, main)
	check(7)
	insert()
	copyPath := filepath.Join(filepath.Dir(main), "copy.go")
	if err := d.QueueSaveFile(copyPath, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Save As")
	waitFile(t, w, d)
	if w.doc.Path() != copyPath || len(w.doc.Breakpoints()) != 0 {
		t.Fatal("Save As migrated definitions")
	}
	openPointFile(t, w, d, main)
	check(7)
	shortcut(t, d, 'w')
	writeFile(t, main, "package main\nfunc main(){}\n")
	openPointFile(t, w, d, main)
	if !w.points.files[sourceKey(main)].stale {
		t.Fatal("external change trusted")
	}
}

func TestBreakpointLaunchReview(t *testing.T) {
	w, d := openDelveFixture(t, filepath.Join(t.TempDir(), "missing"))
	main := w.doc.Path()
	other := filepath.Join(filepath.Dir(main), "other.go")
	writeFile(t, other, "package main\nfunc f(){}\n")
	openPointFile(t, w, d, other)
	breakAt(t, w, d, "func f")
	openPointFile(t, w, d, main)
	writeFile(t, other, "package main\n")
	click(t, d, "Debug")
	click(t, d, "Start Debugging")
	waitDebug(t, w, d, "source review", func() bool { return w.bpView.review })
	if w.bpView.invalid[other] == "" || w.debug.session != nil {
		t.Fatal(w.bpView.invalid)
	}
	click(t, d, "Cancel")
	if w.points.count != 1 || !w.bpView.visible {
		t.Fatal(w.points)
	}
}

func TestDelveMultiFileBreakpoints(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	main := w.doc.Path()
	dir := filepath.Dir(main)
	other, third := filepath.Join(dir, "sum.go"), filepath.Join(dir, "print.go")
	w.closeDocuments(false)
	writeFile(t, main, "package main\nfunc main(){\n answer:=sum(2,3)\n show(answer)\n}\n")
	writeFile(t, other, "package main\nfunc sum(a,b int)int{\n result:=a+b\n return result\n}\n")
	writeFile(t, third, "package main\nimport \"fmt\"\nfunc show(answer int){\n fmt.Println(answer)\n}\n")
	openPointFile(t, w, d, other)
	breakAt(t, w, d, "result:=")
	openPointFile(t, w, d, main)
	breakAt(t, w, d, "answer:=")
	click(t, d, "Debug")
	click(t, d, "Start Debugging")
	waitInspection(t, w, d)
	session := w.debug.session
	if w.doc.ExecutionLine() != 3 || len(w.debug.bindings) != 2 {
		t.Fatal(w.debug.state)
	}
	// Start a batch, then change the requested set before the UI can apply
	// the first response. Only the latest revision can re-enable Continue.
	w.changePoints("", true, 0, "Disable", 0)
	w.wakeDebug()
	if w.debug.update.done == nil || w.debug.canControl(dap.Continue) {
		t.Fatal("did not lock resume during breakpoint sync")
	}
	w.changePoints("", true, 0, "Enable", 0)
	waitDebug(t, w, d, "latest breakpoint revisions", func() bool { return w.debug.canControl(dap.Continue) && len(w.debug.bindings) == 2 })
	if w.doc.Breakpoints()[0].State != editor.BreakpointVerified {
		t.Fatal(w.doc.Breakpoints())
	}
	openPointFile(t, w, d, other)
	if w.debug.session != session || w.doc.ExecutionLine() != 0 || w.doc.Breakpoints()[0].State != editor.BreakpointVerified {
		t.Fatal("same line leaked between sources")
	}
	openPointFile(t, w, d, main)
	if w.doc.ExecutionLine() != 3 {
		t.Fatal("lost paused location")
	}
	click(t, d, "Continue")
	waitInspection(t, w, d)
	if w.doc.ExecutionLine() != 0 {
		t.Fatal("foreign frame painted")
	}
	click(t, d, "Open Source")
	waitFile(t, w, d)
	if w.doc.Path() != other || w.doc.ExecutionLine() != 3 {
		t.Fatal(w.doc.Path(), w.doc.ExecutionLine(), w.files.status, w.debug.inspection.frame(), w.bpView.leave)
	}
	breakAt(t, w, d, "result:=")
	waitDebug(t, w, d, "clear only sum.go", func() bool { return w.debug.canControl(dap.Continue) && len(w.debug.state.Breakpoints) == 1 })
	if w.debug.state.Breakpoints[0].RequestedPath != main {
		t.Fatal(w.debug.state.Breakpoints)
	}
	openPointFile(t, w, d, third)
	breakAt(t, w, d, "fmt.Println")
	waitDebug(t, w, d, "new source while paused", func() bool {
		return w.debug.canControl(dap.Continue) && w.doc.Breakpoints()[0].State == editor.BreakpointVerified
	})
	outside := filepath.Join(t.TempDir(), "outside.go")
	writeFile(t, outside, "package main\n")
	w.OpenPath(outside)
	waitFile(t, w, d)
	click(t, d, "Cancel")
	if w.doc.Path() != third || w.debug.session != session {
		t.Fatal("cancel changed session")
	}
	click(t, d, "Continue")
	waitInspection(t, w, d)
	if w.doc.ExecutionLine() != 4 {
		t.Fatal(w.debug.state)
	}
	w.OpenPath(outside)
	waitFile(t, w, d)
	click(t, d, "Stop and Open")
	waitDebug(t, w, d, "outside workspace", func() bool { return w.debug.cancel == nil })
	if w.doc.Path() == third || w.points.count != 2 {
		t.Fatal(w.doc.Path(), w.points)
	}
}

func TestBreakpointProjectBoundary(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	root := t.TempDir()
	pickFolder(t, w, d, "Open Folder", root)
	path := filepath.Join(requireProject(t, w, root).Root().Path(), "main.go")
	writeFile(t, path, "package main\nfunc main(){}\n")
	openPointFile(t, w, d, path)
	breakAt(t, w, d, "func main")
	pickFolder(t, w, d, "Switch Folder", root)
	if w.points.count != 1 {
		t.Fatal("reopening same project lost definitions")
	}
	pickFolder(t, w, d, "Switch Folder", t.TempDir())
	if w.points.count != 0 || len(w.doc.Breakpoints()) != 0 {
		t.Fatal("breakpoints crossed workspace")
	}
}

func TestDelveSkipInvalidBreakpointSource(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	main := w.doc.Path()
	other := filepath.Join(filepath.Dir(main), "removed.go")
	writeFile(t, other, "package main\nfunc gone(){}\n")
	openPointFile(t, w, d, other)
	breakAt(t, w, d, "func gone")
	openPointFile(t, w, d, main)
	breakAt(t, w, d, "result :=")
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Debug")
	click(t, d, "Start Debugging")
	waitDebug(t, w, d, "invalid breakpoint source", func() bool { return w.bpView.review })
	click(t, d, "Skip and Start")
	waitInspection(t, w, d)
	if w.doc.ExecutionLine() != 6 || len(w.debug.bindings) != 1 || w.points.count != 2 {
		t.Fatal(w.debug.state)
	}
	shortcut(t, d, '2')
	if err := d.SelectText(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("// edit\n"); err != nil {
		t.Fatal(err)
	}
	waitDebug(t, w, d, "source edit", func() bool { return w.debug.cancel == nil })
	if p := w.doc.Breakpoints()[0]; p.Line != 7 || p.State != editor.BreakpointPending {
		t.Fatalf("lost position after stop: %+v", p)
	}
}

func TestBreakpointBindingUsesRequestedPathAndLine(t *testing.T) {
	w, d := openDelveFixture(t, filepath.Join(t.TempDir(), "missing"))
	breakAt(t, w, d, "result :=")
	path := w.doc.Path()
	key := sourceKey(path)
	w.debug.cancel = func() {}
	w.debug.sent = map[string]breakpointFile{key: w.points.files[key]}
	w.debug.state.Breakpoints = []dap.Breakpoint{{RequestedPath: path, Path: filepath.Join(filepath.Dir(path), "other.go"), RequestedLine: 6, Line: 7, Verified: true}}
	w.syncBreakpoints()
	if m := w.doc.Breakpoints()[0]; m.State != editor.BreakpointRejected || m.BoundLine != 0 {
		t.Fatal(m)
	}
	w.debug.state.Breakpoints[0].Path = path
	w.syncBreakpoints()
	if m := w.doc.Breakpoints()[0]; m.State != editor.BreakpointVerified || m.BoundLine != 7 || m.Line != 6 {
		t.Fatal(m)
	}
	w.stopDebug()
	if m := w.doc.Breakpoints()[0]; m.State != editor.BreakpointPending || m.BoundLine != 0 || m.Line != 6 {
		t.Fatal(m)
	}
}
