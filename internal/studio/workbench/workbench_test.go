package workbench

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
)

func openWorkbench(t testing.TB, layout Layout) (*Workbench, *app.Driver) {
	t.Helper()
	invalidator := new(app.Invalidator)
	w := New(layout, invalidator.Invalidate)
	page := ui.NewPage(ui.PageConfig{View: w.View, Theme: w.Theme()})
	d, err := app.NewDriver(desktop.Configure(page, app.Config{Width: 1080, Height: 680, Invalidator: invalidator, OnWake: w.Wake, OnFocusLost: w.DismissCompletion, OnDeactivate: w.DismissCompletion}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return w, d
}

func hit(d *app.Driver, name string) (gfx.Hit, bool) {
	for _, h := range d.Snapshot().Hits {
		if h.Label == name && !h.IsLabel && !h.ID.IsZero() {
			return h, true
		}
	}
	return gfx.Hit{}, false
}

func requireHit(t *testing.T, d *app.Driver, name string) gfx.Hit {
	t.Helper()
	h, ok := hit(d, name)
	if !ok {
		t.Fatalf("no hit with label %q", name)
	}
	return h
}

func center(bounds gfx.Rect) (float32, float32) {
	return bounds.X + bounds.Width/2, bounds.Y + bounds.Height/2
}

func click(t *testing.T, d *app.Driver, name string) {
	t.Helper()
	if err := d.Click(center(requireHit(t, d, name).Bounds)); err != nil {
		t.Fatal(err)
	}
}

func drag(t *testing.T, d *app.Driver, name string, dx, dy float32) {
	t.Helper()
	x, y := center(requireHit(t, d, name).Bounds)
	if err := d.Press(x, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
	if err := d.Move(x+dx, y+dy); err != nil {
		t.Fatal(err)
	}
	if err := d.Release(x+dx, y+dy, gfx.PointerButtonPrimary); err != nil {
		t.Fatal(err)
	}
}

func shortcut(t *testing.T, d *app.Driver, key rune) {
	t.Helper()
	if handled, err := d.ShortcutChord(ui.Primary, key); err != nil || !handled {
		t.Fatalf("Primary+%c: handled=%t, err=%v", key, handled, err)
	}
}

func assertFocus(t *testing.T, d *app.Driver, name string) {
	t.Helper()
	want := requireHit(t, d, name).ID
	if actual := d.Snapshot().Focused; actual != want {
		t.Fatalf("focus=%v, want %q (%v)", actual, name, want)
	}
}

func TestResizePanesIndependently(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	project := requireHit(t, d, "Project panel").Bounds.Width
	bottom := requireHit(t, d, "Tool window").Bounds.Height

	drag(t, d, "Resize project panel", 64, 0)
	drag(t, d, "Resize tool window", 0, -48)
	if got := requireHit(t, d, "Project panel").Bounds.Width; math.Abs(float64(got-project-64)) > 1 {
		t.Fatalf("project width=%v, want %v", got, project+64)
	}
	if got := requireHit(t, d, "Tool window").Bounds.Height; math.Abs(float64(got-bottom-48)) > 1 {
		t.Fatalf("tool height=%v, want %v", got, bottom+48)
	}
	resized := w.Layout()
	if err := d.Resize(MinWidth, MinHeight); err != nil {
		t.Fatal(err)
	}
	if editor := requireHit(t, d, "Editor area").Bounds; editor.Width < editorMinWidth || editor.Height < mainMinHeight {
		t.Fatalf("editor at the minimum window size lost its usable area: %+v", editor)
	}
	if got := requireHit(t, d, "Tool window").Bounds.Height; got < toolsMinHeight {
		t.Fatalf("tools at minimum window size got height %v", got)
	}
	if w.Layout() != resized {
		t.Fatal("window resize changed the saved split ratios")
	}
}

func TestFocusShortcutsAndToolKeysStayInTheirPane(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	assertFocus(t, d, "Go source")
	before := w.Layout()
	shortcut(t, d, '1')
	assertFocus(t, d, "Project panel")
	if w.Layout() != before {
		t.Fatal("the project focus shortcut also changed the layout or the active tool")
	}
	if err := d.Key(gfx.KeyRight, 0); err != nil {
		t.Fatal(err)
	}
	if w.Layout() != before {
		t.Fatal("arrow in the project panel moved a splitter or tool tab")
	}

	click(t, d, "Resize project panel")
	if err := d.Key(gfx.KeyRight, 0); err != nil {
		t.Fatal(err)
	}
	resized := w.Layout()
	if resized.ProjectRatio <= before.ProjectRatio || resized.MainRatio != before.MainRatio || resized.ActiveTool != before.ActiveTool {
		t.Fatalf("arrow on project divider affected the wrong state: %+v", resized)
	}

	shortcut(t, d, '3')
	assertFocus(t, d, "Tool window")
	click(t, d, "Terminal")
	if err := d.Key(gfx.KeyRight, 0); err != nil {
		t.Fatal(err)
	}
	if got := w.Layout(); got.ActiveTool != "problems" || got.ProjectRatio != resized.ProjectRatio || got.MainRatio != resized.MainRatio {
		t.Fatalf("arrow on a tool tab affected the wrong state: %+v", got)
	}
	assertFocus(t, d, "Problems")
	shortcut(t, d, '2')
	assertFocus(t, d, "Go source")
}

func TestCollapseAndReopenPanelsPreservesSizingAndFocus(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	before := w.Layout()
	click(t, d, "Hide Project")
	shortcut(t, d, 'j')
	for _, name := range []string{"Project panel", "Resize project panel", "Tool window", "Resize tool window"} {
		if _, ok := hit(d, name); ok {
			t.Fatalf("hidden %q still has an interactive hit", name)
		}
	}
	assertFocus(t, d, "Go source")
	shortcut(t, d, '1')
	assertFocus(t, d, "Project panel")
	shortcut(t, d, '3')
	assertFocus(t, d, "Tool window")
	if got := w.Layout(); got != before {
		t.Fatalf("reopened layout = %+v, want %+v", got, before)
	}
}

func TestScratchKeepsContentAcrossWorkbenchFocusChanges(t *testing.T) {
	_, d := openWorkbench(t, DefaultLayout())
	assertFocus(t, d, "Go source")
	if err := d.Type("// 中文\n"); err != nil {
		t.Fatal(err)
	}
	source := func() string {
		for _, hit := range d.Snapshot().Hits {
			if hit.Label == "Go source" && hit.Role == gfx.RoleTextField {
				return hit.Value
			}
		}
		t.Fatal("the workbench has no actual Go text field")
		return ""
	}
	edited := source()
	if !strings.HasPrefix(edited, "// 中文\npackage main") {
		t.Fatalf("wrong initial scratch edit: %q", edited)
	}
	shortcut(t, d, '3')
	assertFocus(t, d, "Tool window")
	if err := d.Type("ignored"); !errors.Is(err, app.ErrNoTextInput) {
		t.Fatalf("typing outside the editor should not reach it: %v", err)
	}
	shortcut(t, d, 'b')
	shortcut(t, d, '2')
	assertFocus(t, d, "Go source")
	if got := source(); got != edited {
		t.Fatalf("panel or focus changes lost the scratch edit: %q", got)
	}
}

func TestDebugPreviewAndNewDocument(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	if err := d.Key(gfx.KeyDown, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(gfx.KeyF8, ui.Primary); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Debug")
	click(t, d, "Preview execution line")
	if got := w.doc.ExecutionLine(); got != 2 || requireHit(t, d, "Clear preview").Disabled {
		t.Fatalf("preview did not show current line and enable clearing: line=%d", got)
	}
	click(t, d, "Clear preview")
	if w.doc.ExecutionLine() != 0 || !requireHit(t, d, "Clear preview").Disabled {
		t.Fatal("preview did not clear")
	}
	click(t, d, "Preview execution line")
	if w.doc.ExecutionLine() != 2 || len(w.doc.Breakpoints()) != 1 || w.doc.Dirty() {
		t.Fatal("debug markers should not edit the document")
	}
	shortcut(t, d, 'n')
	if w.doc.ExecutionLine() != 0 || len(w.doc.Breakpoints()) != 0 || w.doc.Name() != "Untitled.go" {
		t.Fatal("debug state leaked into the new document")
	}
}
