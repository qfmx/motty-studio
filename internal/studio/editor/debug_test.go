package editor

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/document"
)

func sourceEditor(value string) *Editor {
	return newEditor("debug.go", document.Opened{Value: value, Endings: make([]byte, strings.Count(value, "\n"))})
}

func requireBreakpointHit(t *testing.T, d *app.Driver, name string) gfx.Hit {
	t.Helper()
	for _, hit := range d.Snapshot().Hits {
		if hit.Label == name && !hit.IsLabel && !hit.ID.IsZero() {
			return hit
		}
	}
	t.Fatalf("no hit %q", name)
	return gfx.Hit{}
}

func lineY(d *app.Driver, line int) (float32, bool) {
	for _, label := range d.Snapshot().Labels {
		if label.Mono && label.Value == strconv.Itoa(line) {
			return label.Bounds.Y + label.Bounds.Height/2, true
		}
	}
	return 0, false
}

func clickSourceLine(t *testing.T, d *app.Driver, line int) {
	t.Helper()
	y, ok := lineY(d, line)
	if !ok {
		t.Fatalf("line %d isn't painted", line)
	}
	gutter := requireBreakpointHit(t, d, "Breakpoint gutter").Bounds
	if y < gutter.Y || y >= gutter.Y+gutter.Height {
		t.Fatalf("line %d center %v is clipped outside gutter %+v", line, y, gutter)
	}
	must(t, d.Click(gutter.X+gutter.Width/2, y))
}

func assertBreakpoints(t *testing.T, s *Editor, want ...int) {
	t.Helper()
	var got []int
	for _, bp := range s.Breakpoints() {
		got = append(got, bp.Line)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("breakpoints = %v, want %v", got, want)
	}
}

func TestMovedBreakpointUsesActualLineUntilEdited(t *testing.T) {
	s := sourceEditor("package main\nfunc main() {\n\tprintln(1)\n}\n")
	d := openEditor(t, s)
	clickSourceLine(t, d, 2)
	if !s.SetBreakpointBinding(2, 3, BreakpointVerified) || s.Breakpoints()[0].displayLine() != 3 {
		t.Fatal("a relocated breakpoint must show the adapter's line")
	}
	assertBreakpoints(t, s, 2)
	clickSourceLine(t, d, 3)
	assertBreakpoints(t, s)
	clickSourceLine(t, d, 2)
	s.SetBreakpointBinding(2, 300, BreakpointVerified)
	if s.Breakpoints()[0].State != BreakpointRejected {
		t.Fatal("out-of-range adapter location was accepted")
	}
	s.SetBreakpointBinding(2, 3, BreakpointVerified)
	must(t, d.Type("// updated\n\n"))
	bp := s.Breakpoints()[0]
	if bp.Line != 4 || bp.State != BreakpointPending || bp.displayLine() != 4 {
		t.Fatalf("the edit must track the requested line, not the old binding: %+v", bp)
	}
}

func TestBreakpointClickAndExecutionAfterScrollFoldAndZoom(t *testing.T) {
	var src strings.Builder
	src.WriteString("package main\n\nfunc f() {\n\tif true {\n\t\tprintln(\"你好🙂\")\n\t}\n}\n")
	for i := 8; i <= 90; i++ {
		fmt.Fprintf(&src, "// source line %d\n", i)
	}
	s := sourceEditor(src.String())
	d := openEditor(t, s)
	focus := d.Snapshot().Focused
	clickSourceLine(t, d, 5)
	if d.Snapshot().Focused != focus || s.buffer.Caret() != 0 || s.Dirty() {
		t.Fatal("setting a breakpoint moved focus/caret or dirtied the source")
	}
	assertBreakpoints(t, s, 5)
	if !s.SetBreakpointState(5, BreakpointVerified) || s.SetBreakpointState(6, BreakpointVerified) {
		t.Fatal("adapter state must update an existing breakpoint only")
	}

	for _, header := range []int{4, 3} {
		for _, hit := range d.Snapshot().Hits {
			if hit.ID == s.canvas.Parts().At(foldPart(header-1)) {
				must(t, d.Click(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2))
				break
			}
		}
		if !s.folds.IsCollapsed(header - 1) {
			t.Fatalf("fold %d wasn't collapsed by the gutter", header)
		}
	}
	if _, visible := lineY(d, 5); visible {
		t.Fatal("folded line 5 is visible")
	}
	clickSourceLine(t, d, 8)
	assertBreakpoints(t, s, 5, 8)

	gutter := requireBreakpointHit(t, d, "Breakpoint gutter").Bounds
	must(t, d.Scroll(gfx.ScrollEvent{X: gutter.X + 3, Y: gutter.Y + 10, DeltaY: 550, Precise: true}))
	clickSourceLine(t, d, 42)
	assertBreakpoints(t, s, 5, 8, 42)
	zoom := requireBreakpointHit(t, d, "A+").Bounds
	must(t, d.Click(zoom.X+zoom.Width/2, zoom.Y+zoom.Height/2))
	if s.snapshot.FontSize != 16 {
		t.Fatal("zoom button didn't change the source layout")
	}
	clickSourceLine(t, d, 42)
	assertBreakpoints(t, s, 5, 8)

	if !s.SetExecutionLine(5) || s.SetExecutionLine(200) {
		t.Fatal("accepted invalid execution location or rejected a valid one")
	}
	must(t, d.Resize(660, 470)) // redraw the new debugger state
	if s.folds.IsCollapsed(2) || s.folds.IsCollapsed(3) || s.ExecutionLine() != 5 || s.caretLine() != 5 || s.Dirty() {
		t.Fatal("execution line didn't reveal the nested source line without editing")
	}
	y, ok := lineY(d, 5)
	if !ok {
		t.Fatal("execution line wasn't scrolled into view")
	}
	// The breakpoint dot, the execution lane and the number must align to the
	// same visual row after a zoom and an unfold. They remain distinct regions.
	gutter = requireBreakpointHit(t, d, "Breakpoint gutter").Bounds
	dot, bar := false, false
	for _, prim := range d.Snapshot().Primitives {
		b := prim.Bounds
		if math.Abs(float64(b.Y+b.Height/2-y)) > 2 || prim.Color.Alpha == 0 {
			continue
		}
		dot = dot || (b.X >= gutter.X && b.X+b.Width <= gutter.X+gutter.Width && prim.Radius > 0)
		bar = bar || (b.X >= gutter.X-executionWidth && b.X+b.Width <= gutter.X && b.Width == 2)
	}
	if !dot || !bar {
		t.Fatalf("missing aligned adornments: breakpoint=%v, execution=%v", dot, bar)
	}
	if !s.SetExecutionLine(0) || s.ExecutionLine() != 0 {
		t.Fatal("continue/stop did not clear the execution line")
	}
	assertBreakpoints(t, s, 5, 8)
}

func TestBreakpointShortcutAndBlankSpaceAfterEOF(t *testing.T) {
	s := sourceEditor("你好🙂\n")
	d := openEditor(t, s)
	must(t, d.Key(gfx.KeyF8, ui.Primary))
	assertBreakpoints(t, s, 1)
	gutter := requireBreakpointHit(t, d, "Breakpoint gutter").Bounds
	must(t, d.Click(gutter.X+gutter.Width/2, gutter.Y+gutter.Height+30))
	assertBreakpoints(t, s, 1)
	clickSourceLine(t, d, 2) // the trailing empty line is a real editor row
	assertBreakpoints(t, s, 1, 2)
	if !s.SetExecutionLine(2) {
		t.Fatal("trailing empty line wasn't a valid source location")
	}
	must(t, d.Resize(650, 475))
	if len(s.debug.decorations.GutterBars) != 1 || s.debug.decorations.GutterBars[0].Line != 1 || s.debug.span[0].Start != s.debug.span[0].End {
		t.Fatal("empty execution line should still have a gutter marker")
	}
}

func TestBreakpointTracksEditsAndUndoButExecutionClears(t *testing.T) {
	s := sourceEditor("package main\n// 你好\n// target\n")
	d := openEditor(t, s)
	clickSourceLine(t, d, 3)
	if !s.SetBreakpointState(3, BreakpointVerified) || !s.SetExecutionLine(3) {
		t.Fatal("failed to seed debugger state")
	}
	must(t, d.SelectText(0, 0))
	must(t, d.Type("// 新行🙂\n"))
	assertBreakpoints(t, s, 4)
	if s.ExecutionLine() != 0 || s.Breakpoints()[0].State != BreakpointPending {
		t.Fatal("source edits left a stale execution line or verified state")
	}
	chord(t, d, ui.Primary, 'z')
	assertBreakpoints(t, s, 3)
	chord(t, d, ui.Primary|ui.Shift, 'z')
	assertBreakpoints(t, s, 4)
	start := s.buffer.RuneIndex(text.OffsetAt(s.Text(), text.Position{Line: 3}))
	end := s.buffer.RuneIndex(text.OffsetAt(s.Text(), text.Position{Line: 4}))
	must(t, d.SelectText(start, end))
	must(t, d.Key(gfx.KeyBackspace, 0))
	assertBreakpoints(t, s)
}

func TestGoFoldsUsePhysicalSourceLines(t *testing.T) {
	value := "//line other.go:90\nfunc f() { if true {\nprintln(`}\n{`) // }\n}\n}\n"
	var lexer goHighlighter
	got := lexer.foldRanges(value)
	want := []components.CodeEditorFoldRange{{Header: 1, LastLine: 5}}
	if !slices.Equal(got, want) {
		t.Fatalf("fold ranges = %+v, want %+v", got, want)
	}
}

func TestCanceledPreeditKeepsDebuggerState(t *testing.T) {
	s := sourceEditor("package main\n// marked\n// target\n")
	d := openEditor(t, s)
	clickSourceLine(t, d, 2)
	if !s.SetBreakpointState(2, BreakpointVerified) || !s.SetExecutionLine(3) {
		t.Fatal("failed to seed debugger state")
	}
	must(t, d.SelectText(0, s.buffer.RuneCount()))
	must(t, d.Compose("预编辑🙂"))
	assertBreakpoints(t, s, 2)
	if !s.buffer.CancelComposition() {
		t.Fatal("preedit did not cancel")
	}
	must(t, d.Resize(650, 475))
	assertBreakpoints(t, s, 2)
	if s.ExecutionLine() != 3 || s.Breakpoints()[0].State != BreakpointVerified {
		t.Fatal("canceled preedit changed live debugger state")
	}
}
