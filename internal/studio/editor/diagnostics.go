package editor

import (
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"unicode/utf8"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
)

type DiagnosticSeverity uint8

const (
	DiagnosticInfo DiagnosticSeverity = iota
	DiagnosticWarning
	DiagnosticError
	severityCount
)

func (s DiagnosticSeverity) String() string {
	switch s {
	case DiagnosticError:
		return "Error"
	case DiagnosticWarning:
		return "Warning"
	default:
		return "Info"
	}
}

// Diagnostic uses a UTF-8 byte range. An empty span marks a point, including
// end-of-file. Providers must translate their protocol coordinates first.
type Diagnostic struct {
	Span     text.Span
	Severity DiagnosticSeverity
	Message  string
	Source   string
}

// Problem is a diagnostic with its one-based display coordinates.
type Problem struct {
	Diagnostic
	Line, Column int
}

type diagnosticState struct {
	stamp    sourceStamp
	value    string
	preedit  bool
	problems []Problem
	ranges   [severityCount][]text.Span
	points   [severityCount][]text.Span
}

// SetDiagnostics replaces the current diagnostic batch atomically. Old or
// malformed batches cannot replace valid diagnostics, and a nil batch clears.
func (s *Editor) SetDiagnostics(source SourceSnapshot, diagnostics []Diagnostic) bool {
	return s.setDiagnostics(&s.diagnostics, source, diagnostics)
}

// SetServiceDiagnostics updates the language server's layer independently of
// the on-demand local syntax check.
func (s *Editor) SetServiceDiagnostics(source SourceSnapshot, diagnostics []Diagnostic) bool {
	return s.setDiagnostics(&s.serviceDiagnostics, source, diagnostics)
}

func (s *Editor) ClearServiceDiagnostics() { s.serviceDiagnostics = diagnosticState{} }

func (s *Editor) setDiagnostics(state *diagnosticState, source SourceSnapshot, diagnostics []Diagnostic) bool {
	if !s.currentSource(source) {
		return false
	}
	value := s.buffer.String()
	for _, diagnostic := range diagnostics {
		if diagnostic.Severity >= severityCount || !validSourceSpan(value, diagnostic.Span) {
			return false
		}
	}
	state.stamp, state.value, state.preedit = source.stamp, "", false
	if len(diagnostics) > 0 {
		state.value = value
	}
	clear(state.problems)
	state.problems = state.problems[:0]
	for i := range state.ranges {
		state.ranges[i], state.points[i] = state.ranges[i][:0], state.points[i][:0]
	}
	for _, diagnostic := range diagnostics {
		state.problems = append(state.problems, Problem{Diagnostic: diagnostic})
	}
	slices.SortStableFunc(state.problems, compareProblems)
	line, column, prev := 1, 1, 0
	for i := range state.problems {
		problem := &state.problems[i]
		span, severity := problem.Span, problem.Severity
		for _, r := range value[prev:span.Start] {
			if r == '\n' {
				line, column = line+1, 1
			} else {
				column++
			}
		}
		problem.Line, problem.Column = line, column
		prev = span.Start
		if span.Start == span.End {
			points := &state.points[severity]
			if n := len(*points); n == 0 || (*points)[n-1] != span {
				*points = append(*points, span)
			}
			continue
		}
		ranges := &state.ranges[severity]
		if n := len(*ranges); n > 0 && (*ranges)[n-1].End >= span.Start {
			(*ranges)[n-1].End = max((*ranges)[n-1].End, span.End)
		} else {
			*ranges = append(*ranges, span)
		}
	}
	return true
}

func compareProblems(a, b Problem) int {
	if a.Span.Start != b.Span.Start {
		return a.Span.Start - b.Span.Start
	}
	return int(b.Severity) - int(a.Severity)
}

func (s *Editor) currentProblems(state *diagnosticState) []Problem {
	if len(state.problems) == 0 {
		return nil
	}
	stamp := s.sourceStamp()
	if _, composing := s.buffer.Composition(); composing {
		// Byte positions during preedit belong to the transient display buffer.
		// A canceled composition can restore the old marks without accepting
		// any new responses to the old revision.
		if !state.preedit && stamp.path == state.stamp.path && s.buffer.CommittedString() == state.value {
			state.preedit = true
		}
		return nil
	}
	if state.preedit {
		state.preedit = false
		if stamp.path == state.stamp.path && s.buffer.String() == state.value {
			state.stamp = stamp
		}
	}
	if stamp != state.stamp {
		clear(state.problems)
		state.problems, state.value = state.problems[:0], ""
		return nil
	}
	return state.problems
}

// Problems returns a copy of the diagnostics that still match this document.
func (s *Editor) Problems() []Problem {
	local := s.currentProblems(&s.diagnostics)
	remote := s.currentProblems(&s.serviceDiagnostics)
	all := append(slices.Clone(local), remote...)
	if len(local) != 0 && len(remote) != 0 {
		slices.SortStableFunc(all, compareProblems)
	}
	return all
}

// RevealProblem selects the start of a current diagnostic and unfolds its line.
func (s *Editor) RevealProblem(problem Problem) bool {
	if s.snapshot.ReadOnly || (!slices.Contains(s.currentProblems(&s.diagnostics), problem) && !slices.Contains(s.currentProblems(&s.serviceDiagnostics), problem)) {
		return false
	}
	s.revealOffset(problem.Span.Start, problem.Line)
	return true
}

func (s *Editor) revealOffset(offset, line int) {
	s.DismissCompletion()
	s.syncFolds(s.buffer.String())
	s.folds.UnfoldContaining(line - 1)
	s.buffer.MoveTo(s.buffer.RuneIndex(offset), false)
	s.code.Reveal(offset)
}

func (s *Editor) decorateDiagnostics(theme *gfx.Theme) {
	layers := s.diagnosticLayers[:0]
	colors := [...]gfx.Color{theme.InfoColor(), theme.WarningColor(), theme.Danger}
	states := [2]*diagnosticState{&s.diagnostics, &s.serviceDiagnostics}
	for i, state := range states {
		if len(s.currentProblems(state)) == 0 {
			states[i] = nil
		}
	}
	for severity, color := range colors {
		for _, state := range states {
			if state == nil {
				continue
			}
			if spans := state.ranges[severity]; len(spans) > 0 {
				layers = append(layers, components.CodeEditorIndicatorLayer{Spans: spans, Color: color, Style: components.CodeEditorUnderline})
			}
			if spans := state.points[severity]; len(spans) > 0 {
				layers = append(layers, components.CodeEditorIndicatorLayer{Spans: spans, Color: color, Style: components.CodeEditorPointBelow})
			}
		}
	}
	clear(s.diagnosticLayers[len(layers):])
	s.debug.decorations.IndicatorLayers = layers
}

func (s *Editor) IsGo() bool { return s.snapshot.Language == "go" }

// CanCheckGoSyntax bounds the synchronous, on-demand local parser. It is not
// a type checker and does not load the workspace or invoke any tool.
func (s *Editor) CanCheckGoSyntax() bool {
	_, composing := s.buffer.Composition()
	return s.IsGo() && !composing && len(s.buffer.String()) <= maxHighlightBytes
}

func (s *Editor) CheckGoSyntax() bool {
	if !s.CanCheckGoSyntax() {
		return false
	}
	source, ok := s.SourceSnapshot()
	if !ok {
		return false
	}
	return s.SetDiagnostics(source, goSyntaxDiagnostics(source.Value))
}

func goSyntaxDiagnostics(value string) []Diagnostic {
	_, err := parser.ParseFile(token.NewFileSet(), "source.go", value, parser.SkipObjectResolution)
	problems, _ := err.(scanner.ErrorList) // parser uses in-memory source; no I/O errors
	diagnostics := make([]Diagnostic, 0, len(problems))
	for _, problem := range problems {
		start := min(max(0, problem.Pos.Offset), len(value))
		for start < len(value) && !utf8.RuneStart(value[start]) {
			start--
		}
		end := start
		if start < len(value) && value[start] != '\n' {
			end = identifierAt(value, start).End
			if end == start {
				_, n := utf8.DecodeRuneInString(value[start:])
				end += n
			}
		}
		diagnostics = append(diagnostics, Diagnostic{
			Span: text.Span{Start: start, End: end}, Severity: DiagnosticError, Message: problem.Msg,
		})
	}
	return diagnostics
}
