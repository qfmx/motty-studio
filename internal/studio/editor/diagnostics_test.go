package editor

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
)

func TestDiagnosticsFollowSourceThroughScrollAndFold(t *testing.T) {
	const value = "package main\nfunc f() {\n\tprintln(\"中文🙂\")\n}\n"
	s := sourceEditor(value + strings.Repeat("// pad\n", 90))
	d := openEditor(t, s)
	source, _ := s.SourceSnapshot()
	start := strings.Index(source.Value, "中文")
	end := start + len("中文🙂")
	if !s.SetDiagnostics(source, []Diagnostic{
		{Span: text.Span{Start: start, End: end}, Severity: DiagnosticError, Message: "highlight CJK and emoji"},
		{Span: text.Span{Start: start + len("中"), End: end}, Severity: DiagnosticError, Message: "overlapping error"},
		{Span: text.Span{Start: start, End: end}, Severity: DiagnosticWarning, Message: "warning at same source"},
		{Span: text.Span{Start: end, End: end}, Severity: DiagnosticInfo, Message: "point after the emoji"},
	}) {
		t.Fatal("valid diagnostic batch was rejected")
	}
	must(t, d.Resize(660, 470))
	problems := s.Problems()
	if len(problems) != 4 || problems[0].Line != 3 || problems[1].Severity != DiagnosticWarning {
		t.Fatalf("diagnostics not in source/severity order: %+v", problems)
	}
	layers := s.debug.decorations.IndicatorLayers
	if len(layers) != 3 || layers[0].Style != components.CodeEditorPointBelow ||
		!slices.Equal(layers[2].Spans, []text.Span{{Start: start, End: end}}) {
		t.Fatalf("duplicate/overlapping diagnostic ranges were not merged only for paint: %+v", layers)
	}
	errorColor := layers[2].Color
	checkUnderline := func(want bool) {
		t.Helper()
		line, _ := lineY(d, 3)
		painted := false
		for _, p := range d.Snapshot().Primitives {
			if p.Color == errorColor && p.Bounds.Height == 2 && p.Bounds.Width > 0 {
				painted = true
				if math.Abs(float64(line-p.Bounds.Y)) > 16 {
					t.Fatalf("diagnostic painted outside source line: line center=%v, underline=%+v", line, p.Bounds)
				}
			}
		}
		if painted != want {
			t.Fatalf("diagnostic underline visible=%v, want %v", painted, want)
		}
	}
	checkUnderline(true)
	// The same layout also displays breakpoints and the execution layer.
	clickSourceLine(t, d, 3)
	if !s.SetExecutionLine(3) {
		t.Fatal("could not mark execution line")
	}
	must(t, d.Resize(662, 470))
	if len(s.debug.decorations.GutterBars) != 1 || len(s.debug.markers) != 1 {
		t.Fatal("diagnostics displaced debugger adornments")
	}
	checkUnderline(true)
	x := requireBreakpointHit(t, d, "Breakpoint gutter").Bounds
	must(t, d.Scroll(gfx.ScrollEvent{X: x.X + 3, Y: x.Y + 20, DeltaY: 620, Precise: true}))
	checkUnderline(false)
	if !s.RevealProblem(problems[0]) || s.caretLine() != 3 {
		t.Fatal("problem did not resolve to its source row")
	}
	must(t, d.Resize(664, 470))
	checkUnderline(true)
	s.SetExecutionLine(0)
	must(t, d.Scroll(gfx.ScrollEvent{X: x.X + 3, Y: x.Y + 20, DeltaY: -80, Precise: true}))
	fold := requireBreakpointHit(t, d, "Collapse fold").Bounds
	must(t, d.Click(fold.X+fold.Width/2, fold.Y+fold.Height/2))
	checkUnderline(false)
	if !s.RevealProblem(problems[0]) {
		t.Fatal("could not reveal a folded diagnostic")
	}
	must(t, d.Resize(666, 470))
	checkUnderline(true)
}

func TestDiagnosticsRejectStaleBatchesAndDisappearOnEdit(t *testing.T) {
	s := sourceEditor("你好\npackage main\n")
	d := openEditor(t, s)
	source, _ := s.SourceSnapshot()
	good := Diagnostic{Span: text.Span{Start: 0, End: len("你")}, Severity: DiagnosticError, Message: "diagnostic"}
	bad := good
	bad.Span.Start = 1
	if !s.SetDiagnostics(source, []Diagnostic{good}) || s.SetDiagnostics(source, []Diagnostic{bad}) || len(s.Problems()) != 1 {
		t.Fatal("an invalid batch changed the current diagnostic")
	}
	other := sourceEditor(source.Value)
	if other.SetDiagnostics(source, []Diagnostic{good}) {
		t.Fatal("diagnostics leaked across editor instances")
	}
	must(t, d.Type("// "))
	if len(s.Problems()) != 0 || s.SetDiagnostics(source, []Diagnostic{good}) {
		t.Fatal("stale diagnostic survived edit or stale publication")
	}
	chord(t, d, ui.Primary, 'z')
	if s.Text() != source.Value || s.SetDiagnostics(source, []Diagnostic{good}) {
		t.Fatal("an old diagnostic was revived by Undo")
	}
}

func TestGoSyntaxCheckIncludesEOFAndCanClearResults(t *testing.T) {
	s := sourceEditor("package main\nfunc f() {\n\tprintln(\"中文🙂\")\n")
	if !s.CheckGoSyntax() {
		t.Fatal("local syntax check unavailable")
	}
	problems := s.Problems()
	if len(problems) == 0 || problems[0].Span != (text.Span{Start: len(s.Text()), End: len(s.Text())}) {
		t.Fatalf("syntax checker did not place the incomplete block at EOF: %+v", problems)
	}
	s.buffer.MoveTo(s.buffer.RuneCount(), false)
	s.buffer.Type("}\n")
	if !s.CheckGoSyntax() || len(s.Problems()) != 0 {
		t.Fatalf("fixed source still has diagnostics: %v", s.Problems())
	}
}

func TestDiagnosticsDoNotPaintOnChinesePreedit(t *testing.T) {
	s := sourceEditor("package main\n// 中文🙂\n")
	d := openEditor(t, s)
	source, _ := s.SourceSnapshot()
	start := strings.Index(source.Value, "中文")
	good := Diagnostic{Span: text.Span{Start: start, End: len(source.Value) - 1}, Severity: DiagnosticError, Message: "diagnostic"}
	if !s.SetDiagnostics(source, []Diagnostic{good}) {
		t.Fatal("couldn't install diagnostic")
	}
	must(t, d.SelectText(0, 4))
	must(t, d.Compose("预编辑内容"))
	if len(s.Problems()) != 0 || len(s.debug.decorations.IndicatorLayers) != 0 {
		t.Fatal("diagnostics painted committed offsets against a preedit buffer")
	}
	if !s.buffer.CancelComposition() {
		t.Fatal("preedit did not cancel")
	}
	must(t, d.Resize(642, 480))
	if len(s.Problems()) != 1 || len(s.debug.decorations.IndicatorLayers) != 1 || s.SetDiagnostics(source, nil) {
		t.Fatal("cancel must restore matching marks without accepting an old response")
	}
}

func TestServiceDiagnosticsDoNotClearLocalSyntaxResults(t *testing.T) {
	s := sourceEditor("package main\nfunc f() {\n")
	if !s.CheckGoSyntax() {
		t.Fatal("could not check local syntax")
	}
	local := s.Problems()
	if len(local) == 0 {
		t.Fatal("expected a local syntax error")
	}
	source, _ := s.SourceSnapshot()
	remote := Diagnostic{Span: text.Span{Start: 0, End: 7}, Severity: DiagnosticWarning, Source: "gopls", Message: "server warning"}
	if !s.SetServiceDiagnostics(source, []Diagnostic{remote}) || len(s.Problems()) != len(local)+1 {
		t.Fatalf("server diagnostics did not coexist: %+v", s.Problems())
	}
	if !s.SetServiceDiagnostics(source, nil) || !slices.Equal(s.Problems(), local) {
		t.Fatalf("empty server diagnostics cleared local findings: %+v", s.Problems())
	}
}
