package workbench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"motty/internal/studio/languages/golang"
	"motty/internal/studio/lsp"
)

// Opt in with an installed, pinned executable. This fixture has no external
// dependencies, and tool caches/telemetry settings are isolated for the test.
func testedGopls(t *testing.T) string {
	t.Helper()
	path := os.Getenv("STUDIO_TEST_GOPLS")
	if path == "" {
		t.Skip("set STUDIO_TEST_GOPLS to the pinned gopls executable")
	}
	if !filepath.IsAbs(path) {
		t.Fatal("STUDIO_TEST_GOPLS must be absolute")
	}
	profile := t.TempDir()
	t.Setenv("APPDATA", profile)
	t.Setenv("LOCALAPPDATA", profile)
	t.Setenv("XDG_CONFIG_HOME", profile)
	version, err := exec.Command(path, "version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "golang.org/x/tools/gopls "+golang.TestedVersion {
		t.Fatalf("need gopls %s: %s (%v)", golang.TestedVersion, version, err)
	}
	return path
}

func TestGoplsWorkspace(t *testing.T) {
	path := testedGopls(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "main.go")
	lib := filepath.Join(root, "lib")
	if err := os.Mkdir(lib, 0o700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(lib, "target.go")
	const original = "package demo\nimport \"example.invalid/studiofixture/lib\"\nfunc f() {\n\t_ = missingName\n\t_ = \"中文🙂\"; _ = lib.Target{}\n}\n"
	writeFile(t, filepath.Join(root, "go.mod"), "module example.invalid/studiofixture\n\ngo 1.27.0\n")
	writeFile(t, file, original)
	writeFile(t, other, "package lib\r\ntype Target struct { StudioField int }\r\n")
	w, d := openWorkbench(t, DefaultLayout())
	cfg := golang.Config(path, root)
	cfg.Wake = w.files.wake
	cfg.Env = append(cfg.Env, "GOENV=off", "GOWORK=off")
	service, err := lsp.Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	w.AttachLanguage(service)
	w.OpenPath(file)
	waitFile(t, w, d)
	waitLanguage(t, d, "initial type diagnostic", func() bool {
		for _, problem := range w.doc.Problems() {
			if strings.Contains(problem.Message, "missingName") && problem.Line == 4 {
				return true
			}
		}
		return false
	}, service)
	selectWord := func(word string, relative int, count int) {
		t.Helper()
		value := w.doc.Text()
		index := strings.Index(value, word)
		if index < 0 {
			t.Fatalf("missing %q in %q", word, value)
		}
		start := utf8.RuneCountInString(value[:index+relative])
		if err := d.SelectText(start, start+count); err != nil {
			t.Fatal(err)
		}
	}
	key := func(key gfx.Key, mods gfx.Modifiers) {
		t.Helper()
		if err := d.Key(key, mods); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(value string) {
		t.Helper()
		if err := d.Type(value); err != nil {
			t.Fatal(err)
		}
	}
	selectWord("Target{}", len("Target{}"), 0)
	insert(".Stu")
	key(gfx.KeySpace, gfx.ModifierControl)
	waitLanguage(t, d, "gopls completion for unsaved selector", func() bool {
		_, ok := hit(d, "StudioField")
		return ok
	}, service)
	click(t, d, "StudioField")
	if !strings.Contains(w.doc.Text(), "Target{}.StudioField") {
		t.Fatalf("gopls text edit wasn't applied: %q", w.doc.Text())
	}
	expectFile(t, file, original)
	selectWord("missingName", 0, len("missingName"))
	insert("1")
	// Wait for a new empty publish, not just the immediate UI invalidation.
	waitLanguage(t, d, "gopls cleared repaired diagnostic", func() bool {
		publication, ok := service.Diagnostics()
		return ok && string(publication.Diagnostics) == "[]" && w.analysis.id == publication.Document && w.analysis.generation == publication.Generation && w.analysis.publication == publication.Sequence && w.analysis.diagnostics.done == nil && len(w.doc.Problems()) == 0
	}, service)
	// Jump to a declaration that exists only in the unsaved buffer.
	selectWord("_ = 1", 0, len("_ = 1"))
	insert("localName := 1; _ = localName")
	selectWord("_ = localName", len("_ = local"), 0)
	key(gfx.KeyF12, 0)
	waitLanguage(t, d, "definition in unsaved source", func() bool { return w.files.status == "Go definition: main.go" }, service)
	want := utf8.RuneCountInString(w.doc.Text()[:strings.Index(w.doc.Text(), "localName :=")])
	if state := d.Snapshot().Editor; state == nil || state.Selection[1] != want || w.doc.Path() != file {
		t.Fatalf("definition did not focus the unsaved declaration: %+v", state)
	}
	selectWord("Target{}", len("Tar"), 0)
	sourceDoc := w.doc
	key(gfx.KeyF12, 0)
	waitLanguage(t, d, "cross-file definition opened target", func() bool { return w.doc.Path() == other && !w.files.busy }, service)
	if sourceDoc.Path() != file || !sourceDoc.Dirty() {
		t.Fatal("cross-file definition lost unsaved changes")
	}
	if state := d.Snapshot().Editor; state == nil || state.Selection[1] != len("package lib\ntype ") {
		t.Fatalf("cross-file definition selected the wrong location: %+v", state)
	}
	if w.tabs.preview != 0 || len(w.entries) != 3 {
		t.Fatal("definition target should have its own permanent tab")
	}
	requireHit(t, d, "Tab target.go")
	click(t, d, "Back")
	if w.doc != sourceDoc || !w.doc.Dirty() {
		t.Fatal("navigation back lost original edits")
	}
	assertFocus(t, d, "Go source")
}

func waitLanguage(t *testing.T, d *app.Driver, reason string, ready func() bool, service *lsp.Service) {
	t.Helper()
	deadline := time.After(55 * time.Second)
	for {
		if err := d.Pump(); err != nil {
			t.Fatal(err)
		}
		if ready() {
			return
		}
		select {
		case <-d.Wakes():
		case <-deadline:
			t.Fatalf("timed out: %s (service = %+v)", reason, service.Status())
		}
	}
}

func TestST020GoplsCrossFileOverlay(t *testing.T) {
	command := testedGopls(t)
	root := docDir(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.invalid/overlays\n\ngo 1.27.0\n")
	a, b := filepath.Join(root, "model.go"), filepath.Join(root, "consumer.go")
	const model = "package demo\n"
	const consumer = "package demo\nfunc use() { _ = Draft{}.Cro }\n"
	writeFile(t, a, model)
	writeFile(t, b, consumer)
	w, d := openWorkbench(t, DefaultLayout())
	cfg := golang.Config(command, root)
	cfg.Wake = w.files.wake
	cfg.Env = append(cfg.Env, "GOENV=off", "GOWORK=off")
	s, err := lsp.Start(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	w.AttachLanguage(s)
	openPointFile(t, w, d, b)
	second := w.openDocument
	openPointFile(t, w, d, a)
	first := w.openDocument
	if err := d.SelectText(len(model), len(model)); err != nil {
		t.Fatal(err)
	}
	typeString(t, d, "// 尚未保存🙂\ntype Draft struct { CrossFileField int }\n")
	click(t, d, "Tab consumer.go")
	caret := strings.Index(consumer, "Cro") + 3
	if err := d.SelectText(caret, caret); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(gfx.KeySpace, gfx.ModifierControl); err != nil {
		t.Fatal(err)
	}
	waitLanguage(t, d, "completion from an unsaved sibling", func() bool { _, ok := hit(d, "CrossFileField"); return ok }, s)
	click(t, d, "CrossFileField")
	if !strings.Contains(w.doc.Text(), "Draft{}.CrossFileField") || !second.doc.Dirty() {
		t.Fatal(w.doc.Text())
	}
	if err := d.SelectText(caret, caret); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(gfx.KeyF12, 0); err != nil {
		t.Fatal(err)
	}
	waitLanguage(t, d, "definition in the unsaved sibling", func() bool { return w.openDocument == first }, s)
	want := utf8.RuneCountInString(first.doc.Text()[:strings.Index(first.doc.Text(), "CrossFileField")])
	if state := d.Snapshot().Editor; state == nil || state.Selection[1] != want || !w.doc.Dirty() || len(w.entries) != 3 {
		t.Fatalf("wrong overlay/position: %+v, want %d", state, want)
	}
	click(t, d, "Back")
	if w.openDocument != second || !w.doc.Dirty() || s.Status().Documents != 2 || s.Status().Restarts != 0 {
		t.Fatal("draft or session lost", s.Status())
	}
	expectFile(t, a, model)
	expectFile(t, b, consumer)
}
