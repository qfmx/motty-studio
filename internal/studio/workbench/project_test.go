package workbench

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"motty/internal/studio/lsp"
	"motty/internal/studio/workspace"
)

func pickFolder(t *testing.T, w *Workbench, d *app.Driver, button, path string) {
	t.Helper()
	if err := d.QueueOpenDirectory(path, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, button)
	waitFile(t, w, d)
}

func requireProject(t *testing.T, w *Workbench, path string) *workspace.Session {
	t.Helper()
	root, err := workspace.Inspect(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	s := w.folder.current
	if s == nil || !s.Root().Same(root) || s.Root().Path() != root.Path() {
		t.Fatalf("expected project %q: %s", path, w.files.status)
	}
	return s
}

func TestST015FolderMenuAndSwitch(t *testing.T) {
	layout := DefaultLayout()
	layout.ProjectHidden = true
	w, d := openWorkbench(t, layout)
	t.Cleanup(w.ShutdownProject)
	a, b := filepath.Join(t.TempDir(), "中文 project"), filepath.Join(t.TempDir(), "中文 project")
	for _, p := range []string{a, b} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	click(t, d, "File")
	pickFolder(t, w, d, "Open Folder…", a)
	first := requireProject(t, w, a)
	if first.Trusted() || w.layout.ProjectHidden || w.doc.Dirty() || w.language.service != nil || w.debug.config != nil {
		t.Fatal("expected a visible, empty, restricted project")
	}
	if first.StartTool(func(context.Context) { t.Error("restricted project launched tool") }) {
		t.Fatal("restricted mode permitted startup")
	}
	if err := d.Type("package local"); err != nil {
		t.Fatal(err)
	}
	doc := w.doc
	pickFolder(t, w, d, "Switch Folder", a)
	if w.files.confirm || w.doc != doc || w.folder.current != first || !w.doc.Dirty() {
		t.Fatal("same root disturbed the draft")
	}
	pickFolder(t, w, d, "Switch Folder", b)
	click(t, d, "Cancel")
	if w.doc != doc || w.folder.current != first || !w.doc.Dirty() {
		t.Fatal("canceled switch lost a draft")
	}
	pickFolder(t, w, d, "Switch Folder", b)
	click(t, d, "Discard")
	waitFile(t, w, d)
	second := requireProject(t, w, b)
	if second == first || w.doc == doc || w.doc.Dirty() {
		t.Fatal("same-name roots were not isolated")
	}
	pickFolder(t, w, d, "Switch Folder", a)
	if requireProject(t, w, a) == first {
		t.Fatal("reused the first session")
	}
	click(t, d, "Hide Project")
	click(t, d, "File")
	click(t, d, "Close Project")
	waitFile(t, w, d)
	if w.folder.current != nil || w.doc.Name() != "scratch.go" {
		t.Fatal("close did not return to welcome", w.folder.menu, w.files.status, w.doc.Name())
	}
	requireHit(t, d, "Open Folder")
}

func TestST015InvalidFolderAndDirtyFile(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	dir := t.TempDir()
	file := filepath.Join(dir, "draft.go")
	writeFile(t, file, "package main\n")
	pickOpen(t, d, file)
	waitFile(t, w, d)
	if err := d.Type("// draft\n"); err != nil {
		t.Fatal(err)
	}
	doc := w.doc
	if err := d.QueueOpenDirectory("", app.ErrCanceled); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Open Folder")
	if w.files.busy || w.files.confirm || w.doc != doc {
		t.Fatal("picker cancel changed the file")
	}
	for _, bad := range []string{file, filepath.Join(dir, "missing")} {
		pickFolder(t, w, d, "Open Folder", bad)
		if w.files.confirm || w.doc != doc || !strings.Contains(w.files.status, "failed") {
			t.Fatal("invalid folder must fail before prompting for the draft", w.files.status)
		}
	}
	pickFolder(t, w, d, "Open Folder", dir)
	click(t, d, "Cancel")
	if w.folder.current != nil || w.doc != doc || !doc.Dirty() {
		t.Fatal("lost the single-file draft")
	}
	pickFolder(t, w, d, "Open Folder", dir)
	click(t, d, "Save and Continue")
	waitFile(t, w, d)
	requireProject(t, w, dir)
	expectFile(t, file, "// draft\npackage main\n")
	pickOpen(t, d, file)
	waitFile(t, w, d)
	if err := d.Type("// local\n"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, file, "package external\n")
	pickFolder(t, w, d, "Switch Folder", t.TempDir())
	click(t, d, "Save and Continue")
	waitFile(t, w, d)
	if !w.files.conflict || !w.doc.Dirty() {
		t.Fatal("conflict lost the draft")
	}
	requireProject(t, w, dir)
	expectFile(t, file, "package external\n")
	click(t, d, "Keep Editing")
	click(t, d, "Close Project")
	click(t, d, "Cancel")
	requireProject(t, w, dir)
}

func TestST015ReplacementDuringPrompt(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	a := t.TempDir()
	b := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(b, 0700); err != nil {
		t.Fatal(err)
	}
	pickFolder(t, w, d, "Open Folder", a)
	if err := d.Type("keep me"); err != nil {
		t.Fatal(err)
	}
	pickFolder(t, w, d, "Switch Folder", b)
	if err := os.Rename(b, b+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(b, 0700); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Discard")
	waitFile(t, w, d)
	requireProject(t, w, a)
	if !w.doc.Dirty() || w.doc.Text() != "keep me" || !strings.Contains(w.files.status, "changed") {
		t.Fatal("applied discard before confirming target identity", w.files.status)
	}
}

func TestST015LateCheckIgnored(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	a, b := t.TempDir(), t.TempDir()
	first, err := workspace.Inspect(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	unblock := make(chan struct{})
	canceled := make(chan struct{})
	w.folder.inspect = func(ctx context.Context, path string) (workspace.Root, error) {
		if path != a {
			return workspace.Inspect(ctx, path)
		}
		<-ctx.Done()
		close(canceled)
		<-unblock
		return first, nil
	}
	if err := d.QueueOpenDirectory(a, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Open Folder")
	stale := w.folder.check.done
	click(t, d, "Cancel Check")
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("probe was not canceled")
	}
	pickFolder(t, w, d, "Open Folder", b)
	close(unblock)
	select {
	case <-stale:
	case <-time.After(2 * time.Second):
		t.Fatal("old probe did not finish")
	}
	w.Wake()
	requireProject(t, w, b)
}

func TestST015TrustScopeAndClose(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	a := t.TempDir()
	pickFolder(t, w, d, "Open Folder", a)
	if err := d.Type("// unsaved"); err != nil {
		t.Fatal(err)
	}
	doc := w.doc
	click(t, d, "Trust Folder…")
	click(t, d, "Stay Restricted")
	if w.folder.current.Trusted() {
		t.Fatal("declined trust was granted")
	}
	start := func() <-chan struct{} {
		t.Helper()
		click(t, d, "Trust Folder…")
		click(t, d, "Trust Once")
		waitFile(t, w, d)
		done := make(chan struct{})
		if !requireProject(t, w, a).StartTool(func(ctx context.Context) { <-ctx.Done(); close(done) }) {
			t.Fatal("explicit trust did not enable tools")
		}
		return done
	}
	stopped := start()
	click(t, d, "Revoke Trust")
	waitFile(t, w, d)
	select {
	case <-stopped:
	default:
		t.Fatal("revoked project still has a tool")
	}
	if w.folder.current.Trusted() || w.doc != doc || !w.doc.Dirty() {
		t.Fatal("revoking trust changed the draft")
	}
	stopped = start()
	click(t, d, "Close Project")
	click(t, d, "Discard")
	waitFile(t, w, d)
	select {
	case <-stopped:
	default:
		t.Fatal("close returned before tool cleanup")
	}
	pickFolder(t, w, d, "Open Folder", a)
	if requireProject(t, w, a).Trusted() {
		t.Fatal("trust leaked into a new session")
	}
}

func TestST015LeaveExplicitLanguageWorkspace(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	root := t.TempDir()
	p := filepath.Join(root, "main.go")
	writeFile(t, p, "package main\n")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s, err := lsp.Start(t.Context(), lsp.Config{Command: exe, Root: root, Wake: w.files.wake, Args: []string{"-test.run=^TestWorkbenchLanguageChild$"}, Env: []string{"STUDIO_LSP_TEST_LOG=" + filepath.Join(root, "rpc.log")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	w.AttachLanguage(s)
	pickOpen(t, d, p)
	waitFile(t, w, d)
	waitLanguage(t, d, "service ready", func() bool { return s.Status().Phase == "Ready" }, s)
	pickFolder(t, w, d, "Open Folder", root)
	click(t, d, "Cancel")
	if w.language.service != s || s.Status().Phase != "Ready" {
		t.Fatal("cancel stopped the configured service")
	}
	pickFolder(t, w, d, "Open Folder", root)
	click(t, d, "Open in Restricted Mode")
	waitFile(t, w, d)
	requireProject(t, w, root)
	if w.language.service != nil || s.Status().Phase != "Stopped" {
		t.Fatal("service survived project switch", s.Status())
	}
}

func TestST015LeavePausedDelve(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	t.Cleanup(w.ShutdownProject)
	breakAt(t, w, d, "result :=")
	click(t, d, "Debug")
	click(t, d, "Start Debugging")
	waitInspection(t, w, d)
	session := w.debug.session
	target := t.TempDir()
	pickFolder(t, w, d, "Open Folder", target)
	click(t, d, "Cancel")
	if w.debug.session != session || w.doc.ExecutionLine() != 6 {
		t.Fatal("cancel lost paused debug state")
	}
	pickFolder(t, w, d, "Open Folder", target)
	click(t, d, "Open in Restricted Mode")
	waitFile(t, w, d)
	requireProject(t, w, target)
	select {
	case <-session.Done():
	default:
		t.Fatal("project opened before Delve had exited")
	}
	if w.debug.config != nil || w.debug.session != nil || w.debug.inspection != nil || w.doc.ExecutionLine() != 0 {
		t.Fatal("debug state crossed project boundary")
	}
}
