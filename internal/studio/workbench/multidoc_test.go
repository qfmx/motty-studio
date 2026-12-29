package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"motty/internal/studio/lsp"
	"motty/internal/studio/lsp/lsptest"
)

func languageFixture(t *testing.T) (*Workbench, *app.Driver, *lsp.Service, string, string) {
	t.Helper()
	root := docDir(t)
	log := filepath.Join(root, "rpc.log")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, d := openWorkbench(t, DefaultLayout())
	s, err := lsp.Start(t.Context(), lsp.Config{Command: exe, Root: root, Wake: w.files.wake, Args: []string{"-test.run=^TestWorkbenchLanguageChild$"}, Env: []string{"STUDIO_LSP_TEST_LOG=" + log}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	w.AttachLanguage(s)
	return w, d, s, root, log
}

func callFor(t *testing.T, s *lsp.Service, e *openDocument, method string, params any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := s.Call(ctx, e.analysis.id, method, func(lsp.Encoding) any { return params }); err != nil {
		t.Fatal(err)
	}
}

func TestST020WorkspaceProblems(t *testing.T) {
	w, d, s, root, _ := languageFixture(t)
	var docs []*openDocument
	for _, name := range []string{"a.go", "b.go"} {
		path := filepath.Join(root, name)
		writeFile(t, path, "package demo\n")
		openPointFile(t, w, d, path)
		docs = append(docs, w.openDocument)
		callFor(t, s, w.openDocument, "test/ping", nil)
	}
	a, b := docs[0], docs[1]
	publish := func(e *openDocument, version int, message string) {
		uri, _ := lsp.FileURI(e.doc.Path())
		diagnostics := []map[string]any{}
		if message != "" {
			diagnostics = append(diagnostics, map[string]any{"range": lsp.Range{Start: lsp.Position{Character: 2}, End: lsp.Position{Character: 4}}, "message": message, "severity": 1, "source": "gopls"})
		}
		callFor(t, s, b, "test/publish", map[string]any{"uri": uri, "version": version, "diagnostics": diagnostics})
	}
	// Deliver both batches before the next paint, including a replacement and
	// an obsolete version of the background document.
	publish(a, 1, "old")
	publish(b, 2, "B")
	publish(a, 1, "A")
	publish(a, 99, "late")
	pumpUntil(t, d, func() bool { return len(a.doc.Problems()) == 1 && len(b.doc.Problems()) == 1 })
	if w.openDocument != b {
		t.Fatal("publication stole focus")
	}
	click(t, d, "Problems")
	click(t, d, "Error (gopls) · 1:3 · A")
	assertFocus(t, d, "Go source")
	if w.openDocument != a || d.Snapshot().Editor.Selection[1] != 2 {
		t.Fatal("problem navigated to the wrong document")
	}
	requireHit(t, d, "Error (gopls) · 1:3 · B")
	publish(b, 2, "")
	pumpUntil(t, d, func() bool { return len(b.doc.Problems()) == 0 })
	if len(a.doc.Problems()) != 1 {
		t.Fatal("clearing B erased A")
	}
	path := a.doc.Path()
	shortcut(t, d, 'w')
	openPointFile(t, w, d, path)
	reopened := w.openDocument
	publish(reopened, 1, "stale")
	publish(b, 2, "fresh")
	pumpUntil(t, d, func() bool { return len(b.doc.Problems()) == 1 })
	if reopened.docID == a.docID || len(reopened.doc.Problems()) != 0 || a.analysis.id.Instance != 0 {
		t.Fatal("old diagnostics after reopen")
	}
	publish(reopened, 3, "new")
	pumpUntil(t, d, func() bool { return len(reopened.doc.Problems()) == 1 })
	w.AttachLanguage(nil)
	if s.Status().Documents != 0 || len(reopened.doc.Problems()) != 0 || len(b.doc.Problems()) != 0 {
		t.Fatal("detach retained diagnostics or overlays")
	}
}

func TestST020BackgroundSavesAndSaveAs(t *testing.T) {
	w, d, s, root, log := languageFixture(t)
	var docs []*openDocument
	for _, name := range []string{"b.go", "a.go"} {
		path := filepath.Join(root, name)
		writeFile(t, path, "package demo\n")
		openPointFile(t, w, d, path)
		docs = append(docs, w.openDocument)
		typeString(t, d, "// "+name+"\n")
	}
	b, a := docs[0], docs[1]
	callFor(t, s, a, "test/ping", nil)
	release := pauseSave(w)
	savedA := a.doc.Text()
	shortcut(t, d, 's')
	typeString(t, d, "// newer\n")
	click(t, d, "Tab b.go")
	shortcut(t, d, 's')
	pumpUntil(t, d, func() bool { return b.writes.done == nil })
	close(release)
	waitFile(t, w, d)
	callFor(t, s, a, "test/ping", nil)
	expectFile(t, a.doc.Path(), savedA)
	expectFile(t, b.doc.Path(), b.doc.Text())
	if !a.doc.Dirty() || b.doc.Dirty() || w.openDocument != b || a.analysis.id.Revision != a.doc.Revision() {
		t.Fatal("saved revision replaced draft")
	}
	old := b.analysis.id
	copyPath := filepath.Join(root, "copy.go")
	if err := d.QueueSaveFile(copyPath, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Save As")
	waitFile(t, w, d)
	callFor(t, s, b, "test/ping", nil)
	if _, err := s.Call(t.Context(), old, "test/ping", nil); !errors.Is(err, lsp.ErrStale) {
		t.Fatal("old URI still live", err)
	}
	if b.analysis.id.Path != copyPath || s.Status().Documents != 2 {
		t.Fatal("Save As lost another overlay")
	}
	msgs, err := lsptest.Read(log)
	if err != nil {
		t.Fatal(err)
	}
	var lifecycle []string
	saves := map[string]string{}
	for _, msg := range msgs {
		if msg.Method != "textDocument/didSave" && msg.Method != "textDocument/didClose" && msg.Method != "textDocument/didOpen" {
			continue
		}
		var p struct {
			Document struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			t.Fatal(err)
		}
		path, _ := lsp.FilePath(p.Document.URI)
		lifecycle = append(lifecycle, msg.Method+":"+filepath.Base(path))
		if msg.Method == "textDocument/didSave" {
			saves[path] = p.Text
		}
	}
	if len(lifecycle) != 7 || lifecycle[4] != "textDocument/didClose:b.go" || lifecycle[5] != "textDocument/didOpen:copy.go" || saves[a.doc.Path()] != savedA || saves[old.Path] != b.doc.Text() || saves[copyPath] != b.doc.Text() {
		t.Fatal(lifecycle, saves)
	}
}

func TestST020HundredTabsShareService(t *testing.T) {
	w, d, s, root, log := languageFixture(t)
	for i := range 100 {
		path := filepath.Join(root, fmt.Sprintf("source-%03d.go", i))
		writeFile(t, path, "package demo\n")
		openPointFile(t, w, d, path)
	}
	callFor(t, s, w.openDocument, "test/ping", nil)
	if status := s.Status(); status.Documents != 100 || status.Restarts != 0 {
		t.Fatal(status)
	}
	click(t, d, "Back")
	click(t, d, "Forward")
	click(t, d, "Tab Actions")
	click(t, d, "Close All Tabs")
	if s.Status().Documents != 0 {
		t.Fatal("retained closed overlays", s.Status())
	}
	s.Close()
	msgs, err := lsptest.Read(log)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, msg := range msgs {
		counts[msg.Method]++
	}
	if counts["initialize"] != 1 || counts["textDocument/didOpen"] != 100 || counts["textDocument/didClose"] != 100 || counts["exit"] != 1 {
		t.Fatal(counts)
	}
}

func TestST020AttachAndReplacePreview(t *testing.T) {
	w, d, s, root, log := languageFixture(t)
	w.AttachLanguage(nil)
	for _, name := range []string{"a.go", "b.go", "c.go", "notes.txt"} {
		writeFile(t, filepath.Join(root, name), "package demo\n")
	}
	pickFolder(t, w, d, "Open Folder", root)
	waitTree(t, w, d)
	openPointFile(t, w, d, filepath.Join(root, "a.go"))
	a := w.openDocument
	typeString(t, d, "// before attach\n")
	click(t, d, "b.go")
	waitFile(t, w, d)
	b := w.openDocument
	w.AttachLanguage(s)
	callFor(t, s, a, "test/ping", nil)
	if s.Status().Documents != 2 {
		t.Fatal("missing preexisting sources")
	}
	click(t, d, "c.go")
	waitFile(t, w, d)
	c := w.openDocument
	callFor(t, s, c, "test/ping", nil)
	if b.analysis.id.Instance != 0 || s.Status().Documents != 2 || !a.doc.Dirty() {
		t.Fatal("replaced preview still synchronized")
	}
	click(t, d, "notes.txt")
	waitFile(t, w, d)
	callFor(t, s, a, "test/ping", nil)
	if s.Status().Documents != 1 || c.analysis.id.Instance != 0 || w.analysis.id.Instance != 0 {
		t.Fatal("non-Go preview displaced a permanent overlay")
	}
	msgs, err := lsptest.Read(log)
	if err != nil {
		t.Fatal(err)
	}
	opens, closes := 0, 0
	for _, m := range msgs {
		if m.Method == "textDocument/didOpen" {
			opens++
		}
		if m.Method == "textDocument/didClose" {
			closes++
		}
	}
	if opens != 3 || closes != 2 {
		t.Fatal(opens, closes)
	}
}
