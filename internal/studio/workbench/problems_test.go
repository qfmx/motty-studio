package workbench

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

func completionVisible(d *app.Driver) bool {
	for _, hit := range d.Snapshot().Hits {
		if hit.Role == gfx.RoleOption {
			return true
		}
	}
	return false
}

func TestCompletionClosesOnFocusSwitchAndDoesNotReopenOnReturn(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	key := func(key gfx.Key, mods gfx.Modifiers) {
		t.Helper()
		if err := d.Key(key, mods); err != nil {
			t.Fatal(err)
		}
	}
	invoke := func() {
		t.Helper()
		key(gfx.KeySpace, gfx.ModifierControl)
		if !completionVisible(d) {
			t.Fatal("Ctrl+Space did not open completion while source was focused")
		}
	}
	invoke()
	shortcut(t, d, '1')
	assertFocus(t, d, "Project panel")
	if completionVisible(d) {
		t.Fatal("popup remained open over a different panel")
	}
	key(gfx.KeySpace, gfx.ModifierControl)
	shortcut(t, d, '2')
	assertFocus(t, d, "Go source")
	if completionVisible(d) {
		t.Fatal("previous completions resurfaced without a request")
	}
	invoke()
	if err := d.LoseFocus(); err != nil {
		t.Fatal(err)
	}
	if completionVisible(d) {
		t.Fatal("popup remained open when the window lost the keyboard")
	}
	invoke()
	key(gfx.KeyEscape, 0)
	if completionVisible(d) || w.doc.Dirty() {
		t.Fatal("Escape did not dismiss completion without an edit")
	}
}

func TestProblemsViewChecksAndNavigatesToGoSyntaxError(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	path := filepath.Join(t.TempDir(), "diagnostics.go")
	const initial = "package main\nfunc f() {\n\tprintln(\"中文🙂\")\n"
	writeFile(t, path, initial)
	pickOpen(t, d, path)
	waitFile(t, w, d)
	click(t, d, "Problems")
	click(t, d, "Check Go syntax")
	problems := w.doc.Problems()
	if len(problems) == 0 || problems[0].Line != 4 || problems[0].Column != 1 {
		t.Fatalf("syntax check did not report the missing closing brace at EOF: %+v", problems)
	}
	click(t, d, fmt.Sprintf("Error · 4:1 · %s", problems[0].Message))
	assertFocus(t, d, "Go source")
	if got := d.Snapshot().Editor; got == nil || got.Selection[1] != utf8.RuneCountInString(initial) {
		t.Fatalf("jump did not select EOF for a Unicode document: %+v", got)
	}
	if err := d.Type("}\n"); err != nil {
		t.Fatal(err)
	}
	if len(w.doc.Problems()) != 0 || !strings.HasSuffix(w.doc.Text(), "\n}\n") {
		t.Fatal("old problem persisted after editing the marked source")
	}
	click(t, d, "Check Go syntax")
	if len(w.doc.Problems()) != 0 {
		t.Fatal("valid source produced a syntax problem")
	}
}
