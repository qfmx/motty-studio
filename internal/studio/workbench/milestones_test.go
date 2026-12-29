package workbench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
	"motty/internal/studio/workspace"
)

func TestST021WatchConflict(t *testing.T) {
	root := docDir(t)
	path := filepath.Join(root, "sample.go")
	writeFile(t, path, "original")
	w, d := openTree(t, root)
	openPointFile(t, w, d, path)
	typeString(t, d, "draft ")
	writeFile(t, path, "external")
	w.watchDisk()
	pumpUntil(t, d, func() bool { return w.watch.job.done == nil })
	click(t, d, "Keep Editing")
	if w.doc.Text() != "draft original" || w.doc.Base().Check() == nil {
		t.Fatal("watcher changed baseline")
	}
	w.watch.due = time.Time{}
	w.watchDisk()
	pumpUntil(t, d, func() bool { return w.watch.job.done == nil })
	if len(w.files.conflicts) > 0 {
		t.Fatal("duplicate notification")
	}
}

func TestST022MoveWithDraft(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("exclusive rename")
	}
	root := docDir(t)
	if err := os.Mkdir(filepath.Join(root, "a"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "a", "a.go")
	writeFile(t, path, "original")
	w, d := openTree(t, root)
	openPointFile(t, w, d, path)
	typeString(t, d, "draft ")
	s := w.folder.current
	i, n, err := s.Root().InspectSource("a", false)
	if err != nil {
		t.Fatal(err)
	}
	op := workspace.Operation{Kind: "Move", From: "a", To: "b", Source: i, Count: n}
	w.performOperation(s, op)
	waitFile(t, w, d)
	newPath := filepath.Join(root, "b", "a.go")
	if w.doc.Path() != newPath || !w.doc.Dirty() {
		t.Fatal(w.files.status, w.doc.Path())
	}
	w.saveAll()
	waitFile(t, w, d)
	data, err := os.ReadFile(newPath)
	if err != nil || string(data) != "draft original" {
		t.Fatal(err, string(data), w.files.status)
	}
	for _, p := range []string{filepath.Join("b", "a.go"), "..", path} {
		if s.Root().Apply(workspace.Operation{Kind: "New file", To: p}) == nil {
			t.Fatal("unsafe create", p)
		}
	}
}

func TestST023SharedEditor(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	original := w.doc
	shortcut(t, d, '\\')
	if w.groups == nil || w.doc == original || w.doc.Document != original.Document {
		t.Fatal("not shared")
	}
	typeString(t, d, "你好\n")
	if !strings.HasPrefix(original.Text(), "你好\n") {
		t.Fatal("input did not reach split", w.doc.Text())
	}
	w.focusGroup(0, w.openDocument)
	w.files.wake()
	d.Pump()
	shortcut(t, d, 'z')
	if original.Dirty() {
		t.Fatal("shared undo failed")
	}
	w.closeView(0, w.openDocument)
	if w.groups != nil || w.files.batch != nil || len(w.entries) != 1 {
		t.Fatal("close detached document")
	}
}

func TestST023LayoutAndRecovery(t *testing.T) {
	profile, root := t.TempDir(), docDir(t)
	path := filepath.Join(root, "a.go")
	writeFile(t, path, "abc")
	r, err := workspace.Inspect(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	w := New(DefaultLayout(), func() {})
	w.folder.current = workspace.New(r, false)
	w.restoreSession(loadSession(profile, r, w.files.wake))
	o, err := document.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	w.applyOpened(fileResult{opened: &o})
	w.doc.SelectBytes(1, 2)
	w.otherGroup(false)
	w.doc.SelectBytes(3, 3)
	w.finishSession(true)()
	w.ShutdownProject()
	next := New(DefaultLayout(), func() {})
	next.folder.current = workspace.New(r, false)
	next.restoreSession(loadSession(profile, r, next.files.wake))
	defer next.ShutdownProject()
	if next.groups == nil || next.doc.Position().Caret != 3 || len(next.entries) != 1 || next.folder.current.Trusted() {
		t.Fatal("session restore failed", next.files.status)
	}
	next.focusGroup(0, next.openDocument)
	if next.doc.Position().Anchor != 1 {
		t.Fatal("independent selection lost")
	}
	if err := next.doc.Replace("abc", []editor.Replacement{{Start: 0, End: 1, Text: "你好"}}); err != nil {
		t.Fatal(err)
	}
	dir := next.drafts.dir
	next.snapshotDrafts(time.Now())
	next.finishSession(false)()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal("snapshot missing", err, files)
	}
	if err = os.Rename(filepath.Join(dir, files[0].Name()), filepath.Join(dir, "2147483647-dead-1.json")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, "new disk")
	next.restoreSession(loadSession(profile, r, next.files.wake))
	if len(next.drafts.pending) != 1 {
		t.Fatal("no recovery", next.drafts.warning)
	}
	next.recoverDraft(next.drafts.pending[0], false)
	if next.doc.Text() != "你好bc" || !next.doc.Dirty() || next.doc.Path() != "" {
		t.Fatal("external changes not protected")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "new disk" {
		t.Fatal("overwritten")
	}
}

func TestST024ReplaceUndo(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	path := filepath.Join(docDir(t), "test.txt")
	writeFile(t, path, "中文😀\r\n中文\n")
	openPointFile(t, w, d, path)
	shortcut(t, d, 'r')
	requireHit(t, d, "Find text")
	b := &w.finder
	b.Pattern = "["
	b.Regex = true
	w.replaceMatches(true)
	if b.message == "" || w.doc.Dirty() {
		t.Fatal("bad regex changed source")
	}
	b.Pattern = "(中文)"
	b.with = "$1!"
	w.replaceMatches(true)
	if w.doc.Text() != "中文!😀\n中文!\n" {
		t.Fatal(w.doc.Text(), b.message)
	}
	click(t, d, "Undo")
	if w.doc.Dirty() {
		t.Fatal("not one undo")
	}
	draft, _ := w.doc.Snapshot()
	data, _ := draft.Format.Encode(draft.Value, draft.Endings)
	if string(data) != "中文😀\r\n中文\n" {
		t.Fatal(string(data))
	}
	b.Pattern = "^"
	w.findStep(1)
	w.findStep(1)
	if b.index < 0 {
		t.Fatal("zero-length search")
	}
}

func TestST025OverlaySearch(t *testing.T) {
	root := docDir(t)
	writeFile(t, filepath.Join(root, "a.go"), "other")
	writeFile(t, filepath.Join(root, "b.go"), "needle")
	writeFile(t, filepath.Join(root, ".gitignore"), "b.go\n")
	w, d := openTree(t, root)
	openPointFile(t, w, d, filepath.Join(root, "a.go"))
	typeString(t, d, "needle")
	if ok, err := d.ShortcutChord(ui.Primary|ui.Shift, 'f'); !ok || err != nil {
		t.Fatal(err)
	}
	typeString(t, d, "needle")
	pumpUntil(t, d, func() bool { return w.search.cancel == nil })
	if len(w.search.hits) != 1 || w.search.hits[0].id != w.docID {
		t.Fatal(w.search.status, w.search.hits, w.search.Pattern)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	searchProject(ctx, w.folder.current.Root(), w.search.projectQuery, nil, func(p searchPage) bool {
		if len(p.hits) > 0 {
			t.Fatal("cancel ignored")
		}
		return false
	})
}

func TestST026TerminalTrustAndLifetime(t *testing.T) {
	w, d := openTree(t, docDir(t))
	w.newConsole("CMD", ".")
	if w.consoles.active != nil {
		t.Fatal("started restricted")
	}
	if runtime.GOOS != "windows" {
		t.Skip("Windows CMD")
	}
	w.changeTrust(true)
	waitFile(t, w, d)
	w.newConsole("CMD", ".")
	w.newConsole("CMD", ".")
	pumpUntil(t, d, func() bool {
		for _, c := range w.consoles.tabs {
			if c.shell == nil && !c.exited {
				return false
			}
		}
		return true
	})
	tabs := w.consoles.tabs
	if len(tabs) != 2 || tabs[0].shell == nil || tabs[1].shell == nil {
		t.Fatal("terminal startup", w.files.status, w.consoles.active.status)
	}
	requireHit(t, d, "Terminal input")
	if !tabs[1].send([]byte("echo studio-second\r")) {
		t.Fatal("terminal write failed")
	}
	pumpUntil(t, d, func() bool { return strings.Contains(string(tabs[1].screen.AppendRetainedText(nil)), "studio-second") })
	if strings.Contains(string(tabs[0].screen.AppendRetainedText(nil)), "studio-second") {
		t.Fatal("terminal output leaked")
	}
	w.toggleTools()
	if !tabs[0].send([]byte("exit\r")) {
		t.Fatal("hidden session stopped")
	}
	pumpUntil(t, d, func() bool { return tabs[0].exited })
	w.changeTrust(false)
	waitFile(t, w, d)
	for _, c := range tabs {
		select {
		case <-c.shell.Done():
		default:
			t.Fatal("shell leaked")
		}
	}
}

func TestST027RestrictedDiscovery(t *testing.T) {
	w, d := openTree(t, docDir(t))
	w.explicit = map[string]string{"go": filepath.Join(w.projectPath(), "missing.exe")}
	w.detectTools()
	pumpUntil(t, d, func() bool { return w.discovery.ready == nil })
	result := w.discovery.result.Tools["go"]
	if result.Source != "Command line" || result.Problem == "" || w.language.service != nil || w.debug.config != nil {
		t.Fatal("overrode explicit setting", result)
	}
}

// A real child process exits without flushing the draft worker or running
// ShutdownProject. A partially written staging file must not hide good drafts.
func TestST023AbnormalExit(t *testing.T) {
	const child = "STUDIO_TEST_CRASH_PROFILE"
	if profile := os.Getenv(child); profile != "" {
		root, err := workspace.Inspect(t.Context(), filepath.Join(profile, "project"))
		if err != nil {
			t.Fatal(err)
		}
		w := New(DefaultLayout(), func() {})
		w.folder.current = workspace.New(root, false)
		w.restoreSession(loadSession(profile, root, w.files.wake))
		for _, dir := range []string{"left", "right"} {
			o, err := document.Open(filepath.Join(root.Path(), dir, "same.go"))
			if err != nil {
				t.Fatal(err)
			}
			w.applyOpened(fileResult{opened: &o})
			if err = w.doc.Replace(o.Value, []editor.Replacement{{Text: dir + "草稿"}}); err != nil {
				t.Fatal(err)
			}
		}
		w.otherGroup(false)
		w.snapshotDrafts(time.Now())
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			files, _ := filepath.Glob(filepath.Join(w.drafts.dir, "*.json"))
			if len(files) == 2 {
				f, err := os.CreateTemp(w.drafts.dir, ".draft-")
				if err != nil {
					t.Fatal(err)
				}
				f.WriteString(`{"Version":1,`)
				f.Sync()
				os.Exit(23)
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("snapshot timeout")
	}
	profile := t.TempDir()
	dir := filepath.Join(profile, "project")
	for _, name := range []string{"left", "right"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, name, "same.go"), "base")
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestST023AbnormalExit$")
	cmd.Env = append(os.Environ(), child+"="+profile)
	out, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 23 {
		t.Fatalf("child: %v %s", err, out)
	}
	root, err := workspace.Inspect(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	w := New(DefaultLayout(), func() {})
	w.folder.current = workspace.New(root, false)
	w.restoreSession(loadSession(profile, root, w.files.wake))
	defer w.ShutdownProject()
	if len(w.drafts.pending) != 2 {
		t.Fatal("expected two intact drafts", len(w.drafts.pending), w.drafts.warning)
	}
	for _, r := range w.drafts.pending {
		w.recoverDraft(r, false)
		if !w.doc.Dirty() || w.doc.Path() != filepath.Join(root.Path(), r.Path) || w.doc.Text() != filepath.Dir(r.Path)+"草稿base" {
			t.Fatalf("incorrect recovery: %q want %q dirty=%t text=%q want %q", w.doc.Path(), filepath.Join(root.Path(), r.Path), w.doc.Dirty(), w.doc.Text(), filepath.Dir(r.Path)+"草稿base")
		}
		if err = w.doc.Base().Check(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestST027TrustedRestart(t *testing.T) {
	gopls, dlv := testedGopls(t), testedDelve(t)
	root := docDir(t)
	path := filepath.Join(root, "main.go")
	writeFile(t, filepath.Join(root, "go.mod"), "module example.invalid/restart\n\ngo 1.26.0\n")
	writeFile(t, path, "package main\nfunc main(){}\n")
	w, d := openTree(t, root)
	openPointFile(t, w, d, path)
	typeString(t, d, "// unsaved\n")
	w.changeTrust(true)
	waitFile(t, w, d)
	w.SetGoPaths(map[string]string{"gopls": gopls, "dlv": dlv})
	for range 2 {
		prev := w.language.service
		w.detectTools()
		pumpUntil(t, d, func() bool { return w.discovery.ready == nil })
		if w.debug.config == nil || w.language.service == nil || w.language.service == prev || w.language.service.Status().Documents != 1 || !w.doc.Dirty() {
			t.Fatal("could not restart tools", w.discovery.result.Tools, w.discovery.notice, w.files.status)
		}
	}
	w.changeTrust(false)
	waitFile(t, w, d)
	if w.language.service != nil || w.debug.config != nil || !w.doc.Dirty() {
		t.Fatal("revocation failed")
	}
}
