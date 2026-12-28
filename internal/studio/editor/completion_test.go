package editor

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
)

func invokeCompletion(t *testing.T, d *app.Driver) {
	t.Helper()
	must(t, d.Key(gfx.KeySpace, gfx.ModifierControl))
}

func options(d *app.Driver) []gfx.Hit {
	var hits []gfx.Hit
	for _, h := range d.Snapshot().Hits {
		if h.Role == gfx.RoleOption {
			hits = append(hits, h)
		}
	}
	return hits
}

func TestCompletionRespectsIMEAndCommitsOneUndoUnit(t *testing.T) {
	const base = "package main\nvar 完成甲, 完成乙 int\nfunc f() {\n\t完"
	s := sourceEditor(base)
	d := openEditor(t, s)
	end := s.buffer.RuneCount()
	must(t, d.SelectText(end, end))
	invokeCompletion(t, d)
	if got := options(d); len(got) != 2 || !got[0].Selected {
		t.Fatalf("expected both Unicode identifiers, first selected; got %v", got)
	}
	must(t, d.Compose("cheng"))
	// The OS owns Ctrl+Space and navigation during preedit. Verify that
	// even a direct command from the page can't open the completion list.
	s.completeGo()
	if _, composing := s.buffer.Composition(); !composing {
		t.Fatal("completion command consumed native preedit")
	}
	if got := options(d); len(got) != 0 || s.Text() != base {
		t.Fatalf("preedit showed completions or replaced committed source: %q, %v", s.Text(), got)
	}
	must(t, d.Type("成"))
	if s.Text() != base+"成" {
		t.Fatalf("IME commit = %q", s.Text())
	}
	focus := d.Snapshot().Focused
	invokeCompletion(t, d)
	must(t, d.Key(gfx.KeyDown, 0))
	got := options(d)
	if len(got) != 2 || !got[1].Selected {
		t.Fatalf("Down didn't select the next candidate: %+v", got)
	}
	want := strings.TrimSuffix(base, "完") + got[1].Label
	must(t, d.Key(gfx.KeyEnter, 0))
	if s.Text() != want || len(options(d)) != 0 || d.Snapshot().Focused != focus {
		t.Fatalf("Enter did not apply only the selected completion: %q", s.Text())
	}
	chord(t, d, ui.Primary, 'z')
	if s.Text() != base+"成" {
		t.Fatalf("completion wasn't one undo unit: %q", s.Text())
	}
	chord(t, d, ui.Primary|ui.Shift, 'z')
	if s.Text() != want {
		t.Fatalf("completion redo = %q", s.Text())
	}
	must(t, d.Key(gfx.KeyEnter, 0))
	if !strings.HasSuffix(s.Text(), "\n\t") {
		t.Fatal("plain Return did not return to Go editing after the completion popup closed")
	}
}

func TestCompletionFollowsScrolledCaretAndMouseKeepsFocus(t *testing.T) {
	var source strings.Builder
	source.WriteString("package main\n")
	for i := 2; i <= 110; i++ {
		fmt.Fprintf(&source, "// pad %d\n", i)
	}
	value := strings.Replace(source.String(), "// pad 50", "var _ = pri", 1)
	s := sourceEditor(value)
	d := openEditor(t, s)
	caret := s.buffer.RuneIndex(strings.Index(value, "pri") + len("pri"))
	must(t, d.SelectText(caret, caret))
	route := func() gfx.Rect {
		t.Helper()
		a, ok := s.code.CaretBounds()
		if !ok {
			t.Fatal("no source caret geometry")
		}
		return a
	}
	// Put the caret near the center; the initial reveal was at the bottom.
	scroll := func(delta float32) {
		t.Helper()
		viewport := requireBreakpointHit(t, d, "Breakpoint gutter").Bounds
		must(t, d.Scroll(gfx.ScrollEvent{X: viewport.X + 4, Y: viewport.Y + 30, DeltaY: delta, Precise: true}))
	}
	scroll(180)
	invokeCompletion(t, d)
	first := options(d)
	if len(first) != 2 || first[1].Label != "println" {
		t.Fatalf("missing local builtin options: %+v", first)
	}
	a := route()
	scroll(43)
	moved := options(d)
	if len(moved) != 2 || math.Abs(float64(moved[0].Bounds.Y-first[0].Bounds.Y-(route().Y-a.Y))) > 1 {
		t.Fatalf("popup didn't follow the source caret during scrolling: %+v -> %+v", first, moved)
	}
	scroll(580)
	if len(options(d)) != 0 {
		t.Fatal("popup stuck onscreen after its caret scrolled away")
	}
	scroll(-580)
	returned := options(d)
	if len(returned) != 2 {
		t.Fatal("popup didn't follow the caret back into view")
	}
	focus := d.Snapshot().Focused
	b := returned[1].Bounds
	must(t, d.Click(b.X+b.Width/2, b.Y+b.Height/2))
	if len(options(d)) != 0 || d.Snapshot().Focused != focus || !strings.Contains(s.Text(), "var _ = println\n") {
		t.Fatalf("click did not apply the candidate while preserving native editing focus: %v / %q", d.Snapshot().Focused, s.Text())
	}
}

func TestCompletionGeometryFlipsClampsAndHides(t *testing.T) {
	view := gfx.Rect{X: 100, Y: 50, Width: 330, Height: 250}
	anchor := gfx.Rect{X: 415, Y: 265, Width: 2, Height: 21}
	popup, rows := completionRect(view, anchor, 40)
	if rows != maxCompletionRows || popup.Bottom() >= anchor.Y || popup.Right() != view.Right() {
		t.Fatalf("near-edge popup wasn't flipped and clamped: %+v, %d rows", popup, rows)
	}
	anchor.X = view.X - 70
	if _, rows := completionRect(view, anchor, 40); rows != 0 {
		t.Fatal("accepted an anchor hidden by horizontal scroll")
	}
}

func TestCompletionRejectsForeignOldAndMisalignedEdits(t *testing.T) {
	s := sourceEditor("你好")
	s.buffer.MoveTo(2, false)
	old, ok := s.BeginCompletion()
	if !ok {
		t.Fatal("couldn't start completion")
	}
	current, _ := s.BeginCompletion()
	good := CompletionItem{Label: "你好世界", InsertText: "你好世界", Replace: current.Word}
	bad := good
	bad.Replace = text.Span{Start: 1, End: current.Word.End}
	if s.ShowCompletions(old, []CompletionItem{good}) || sourceEditor(s.Text()).ShowCompletions(current, []CompletionItem{good}) {
		t.Fatal("accepted a superseded or foreign request")
	}
	if !s.ShowCompletions(current, []CompletionItem{bad, good}) || len(s.completion.items) != 1 || s.completion.items[0].Replace != good.Replace || s.completion.items[0].Label != good.Label {
		t.Fatal("accepted an edit splitting a UTF-8 character")
	}
	s.buffer.MoveTo(1, false)
	if s.acceptCompletion(0) || s.Text() != "你好" {
		t.Fatal("completion changed source after the caret moved")
	}
	current, _ = s.BeginCompletion()
	s.buffer.Type("x")
	s.buffer.Undo()
	if s.ShowCompletions(current, []CompletionItem{good}) {
		t.Fatal("undo returned to the same text but not the original revision")
	}
}

func TestLocalCompletionFiltersWhileTypingAndReplacesSuffix(t *testing.T) {
	const prefix = "package main\nvar _ = pr"
	s := sourceEditor(prefix + "Tail")
	d := openEditor(t, s)
	caret := s.buffer.RuneIndex(len(prefix))
	must(t, d.SelectText(caret, caret))
	chord(t, d, gfx.ModifierAlt, '/')
	if len(options(d)) < 2 {
		t.Fatal("Alt+/ did not open the local completion popup")
	}
	must(t, d.Type("intl"))
	if got := options(d); len(got) != 1 || got[0].Label != "println" {
		t.Fatalf("typing did not narrow the candidates: %v", got)
	}
	must(t, d.Key(gfx.KeyTab, 0))
	if s.Text() != prefix+"intln" || len(options(d)) != 0 {
		t.Fatalf("Tab did not replace the whole identifier: %q", s.Text())
	}
}

func TestCompletionAdditionalEditsAreAtomicAndUndoable(t *testing.T) {
	const original = "package main\n\nvar x = fm\n"
	s := sourceEditor(original)
	caret := strings.Index(original, "fm") + 2
	s.buffer.MoveTo(caret, false)
	request, _ := s.BeginCompletion()
	insert := strings.Index(original, "\n\n") + 1
	valid := CompletionItem{Label: "fmt", InsertText: "fmt", Replace: request.Word, Additional: []SourceEdit{
		{Span: text.Span{Start: insert, End: insert}, Text: "\nimport \"fmt\"\n"},
	}}
	invalid := valid
	invalid.Additional = []SourceEdit{{Span: request.Word, Text: "overlap"}}
	if !s.ShowCompletions(request, []CompletionItem{invalid, valid}) || len(s.completion.items) != 1 || !s.acceptCompletion(0) {
		t.Fatal("could not select valid candidate after rejecting overlapping edits")
	}
	if want := "package main\n\nimport \"fmt\"\n\nvar x = fmt\n"; s.Text() != want || s.buffer.Caret() != len(want)-1 {
		t.Fatalf("completion = %q, caret = %d", s.Text(), s.buffer.Caret())
	}
	if !s.buffer.Undo() || s.Text() != original || s.buffer.Caret() != caret {
		t.Fatalf("completion and its import did not undo together: %q", s.Text())
	}
}
