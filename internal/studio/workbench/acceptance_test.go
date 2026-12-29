package workbench

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/lsp/lsptest"
	"motty/internal/studio/workspace"
)

// Start at the welcome panel with an empty profile. Follow one document
// through search, split editing, normal shutdown and a second window.
func TestST028RestrictedRoundTrip(t *testing.T) {
	profile := t.TempDir()
	root := filepath.Join(docDir(t), "演示 project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "hello.go")
	writeFile(t, path, "package hello\r\n// original\r\n")
	w, d := prefWorkbench(t, profile)
	pickFolder(t, w, d, "Open Folder", root)
	waitTree(t, w, d)
	requireHit(t, d, "hello.go")
	click(t, d, "Trust Folder…")
	click(t, d, "Stay Restricted")
	if handled, err := d.ShortcutChord(ui.Primary|ui.Shift, 'f'); err != nil || !handled {
		t.Fatal(err)
	}
	typeString(t, d, "original")
	pumpUntil(t, d, func() bool { return w.search.cancel == nil })
	if len(w.search.hits) != 1 {
		t.Fatal(w.search.status)
	}
	h := w.search.hits[0]
	w.search.open = false
	w.openHit(h)
	waitFile(t, w, d)
	if w.doc.Path() != path {
		t.Fatal(w.files.status)
	}
	typeString(t, d, "中文")
	shortcut(t, d, 's')
	waitFile(t, w, d)
	expectFile(t, path, "package hello\r\n// 中文\r\n")
	w.doc.SelectBytes(0, 7)
	shortcut(t, d, '\\')
	w.doc.SelectBytes(8, 13)
	before := w.sessionSnapshot()
	if len(before.Groups[0]) != 1 || len(before.Groups[1]) != 1 {
		t.Fatal(before)
	}
	if w.folder.current.Trusted() || w.language.service != nil || w.debug.config != nil || len(w.consoles.tabs) != 0 {
		t.Fatal("unexpected tool in restricted mode")
	}
	allowed := false
	w.RequestClose(func() { allowed = true })
	pumpUntil(t, d, func() bool { return allowed })
	if err := w.ClosePreferences(); err != nil {
		t.Fatal(err)
	}
	w.ShutdownProject()
	next, driver := prefWorkbench(t, profile)
	click(t, driver, filepath.Base(root))
	waitFile(t, next, driver)
	waitTree(t, next, driver)
	if !reflect.DeepEqual(before, next.sessionSnapshot()) || len(next.entries) != 1 || next.doc.Dirty() || next.folder.current.Trusted() || next.discovery.cancel != nil {
		t.Fatalf("session mismatch: %+v -> %+v", before, next.sessionSnapshot())
	}
}

func TestST028SaveMoveConflict(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("exclusive move unsupported")
	}
	root := docDir(t)
	for _, folder := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(root, folder), 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, folder, "same.go"), "package demo\r\n")
	}
	a, b := filepath.Join(root, "a", "same.go"), filepath.Join(root, "b", "same.go")
	w, d := openTree(t, root)
	openPointFile(t, w, d, b)
	second := w.openDocument
	openPointFile(t, w, d, a)
	first := w.openDocument
	typeString(t, d, "// published\n")
	release := pauseSave(w)
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	shortcut(t, d, 's')
	typeString(t, d, "// later\n")
	w.selectDocument(second)
	w.files.wake()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	typeString(t, d, "// buffer\n")
	close(release)
	release = nil
	waitFile(t, w, d)
	expectFile(t, a, "// published\r\npackage demo\r\n")
	expectFile(t, b, "package demo\r\n")
	if !first.doc.Dirty() || !second.doc.Dirty() || first.doc.Base().Check() != nil {
		t.Fatal("delayed save advanced a draft")
	}
	w.startFind(true)
	w.finder.Pattern = "buffer"
	w.finder.with = "edit"
	w.replaceMatches(true)
	w.finder.open = false
	if !strings.Contains(w.doc.Text(), "edit") {
		t.Fatal(w.finder.message)
	}
	shortcut(t, d, 'z')
	if !strings.Contains(second.doc.Text(), "buffer") {
		t.Fatal("wrong undo target")
	}
	info, count, err := w.folder.current.Root().InspectSource("a", false)
	if err != nil {
		t.Fatal(err)
	}
	w.performOperation(w.folder.current, workspace.Operation{Kind: "Move", From: "a", To: "renamed", Source: info, Count: count})
	waitFile(t, w, d)
	if first.doc.Path() != filepath.Join(root, "renamed", "same.go") || !first.doc.Dirty() || first.doc.Base().Check() != nil {
		t.Fatal(w.files.status)
	}
	writeFile(t, b, "external")
	w.watchDisk()
	pumpUntil(t, d, func() bool { return w.files.conflict })
	copyPath := filepath.Join(root, "copy.go")
	if err := d.QueueSaveFile(copyPath, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Save Copy")
	waitFile(t, w, d)
	expectFile(t, b, "external")
	expectFile(t, copyPath, "// buffer\r\npackage demo\r\n")
	pickFolder(t, w, d, "Switch Folder", t.TempDir())
	click(t, d, "Cancel")
	requireProject(t, w, root)
	if first.doc.Text() != "// published\n// later\npackage demo\n" || !first.doc.Dirty() || second.doc.Dirty() || second.doc.Base().Check() != nil {
		t.Fatal("cancel or save copy changed another document")
	}
}

func TestST028SplitLanguageLifecycle(t *testing.T) {
	w, d, s, root, log := languageFixture(t)
	path := filepath.Join(root, "split.go")
	writeFile(t, path, "package demo\n")
	openPointFile(t, w, d, path)
	e := w.openDocument
	shortcut(t, d, '\\')
	typeString(t, d, "// 草稿\n")
	w.focusGroup(0, e)
	w.files.wake()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 'z')
	if e.doc.Dirty() {
		t.Fatal("undo did not cross views")
	}
	typeString(t, d, "// saved\n")
	w.saveAll()
	waitFile(t, w, d)
	shortcut(t, d, 'w')
	callFor(t, s, e, "test/ping", nil)
	// The scratch tab still occupies the first group. Only its shared
	// view must close, not the group or the document in the second group.
	if w.groups == nil || w.groups.panes[0].views[e] != nil || w.groups.panes[1].views[e] != w.doc || s.Status().Documents != 1 || e.writes.sequence != 1 {
		t.Fatalf("split=%v saves=%d status=%+v text=%q", w.groups != nil, e.writes.sequence, s.Status(), e.doc.Text())
	}
	shortcut(t, d, 'w')
	s.Close()
	messages, err := lsptest.Read(log)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, m := range messages {
		counts[m.Method]++
	}
	for _, method := range []string{"didOpen", "didSave", "didClose"} {
		if counts["textDocument/"+method] != 1 {
			t.Fatal(method, counts)
		}
	}
}

func TestST028SessionSafety(t *testing.T) {
	for _, scenario := range []string{"missing", "damaged", "replaced"} {
		t.Run(scenario, func(t *testing.T) {
			profile, root := t.TempDir(), docDir(t)
			path := filepath.Join(root, "file.go")
			writeFile(t, path, "original")
			w, d := prefWorkbench(t, profile)
			pickFolder(t, w, d, "Open Folder", root)
			waitTree(t, w, d)
			openPointFile(t, w, d, path)
			sessionPath := filepath.Join(filepath.Dir(w.drafts.dir), "layout.json")
			click(t, d, "Close Project")
			waitFile(t, w, d)
			switch scenario {
			case "missing":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "damaged":
				writeFile(t, sessionPath, `{"Version":72}`)
			case "replaced":
				if err := os.Rename(root, root+"-previous"); err != nil {
					t.Fatal(err)
				}
				defer os.RemoveAll(root + "-previous")
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
				writeFile(t, path, "replacement")
			}
			pickFolder(t, w, d, "Open Folder", root)
			if w.doc.Path() != "" || w.folder.current.Trusted() || w.language.service != nil || len(w.entries) != 1 {
				t.Fatal("unsafe session restore", w.files.status)
			}
			if scenario == "damaged" {
				click(t, d, "Close Project")
				waitFile(t, w, d)
				expectFile(t, sessionPath, `{"Version":72}`)
			}
		})
	}
}
