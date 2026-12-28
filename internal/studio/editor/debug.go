package editor

import (
	"slices"
	"strings"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/text"
)

type BreakpointState uint8

const (
	BreakpointPending BreakpointState = iota
	BreakpointVerified
	BreakpointRejected
	BreakpointDisabled
)

// Breakpoint uses a one-based source line, as DAP does by default.
type Breakpoint struct {
	ID        int // stable workspace identity; zero until assigned by the owner
	Line      int
	State     BreakpointState
	BoundLine int // nonzero only if the adapter moved the breakpoint
}

func (bp Breakpoint) displayLine() int {
	if bp.BoundLine > 0 {
		return bp.BoundLine
	}
	return bp.Line
}

type debugLines struct {
	breakpoints []Breakpoint // sorted, unique and independent of view rows
	execution   int          // one-based; zero means no paused location
	revision    uint64
	preeditBase string
	preedit     bool
	edits       []text.LineEdit
	markers     []components.CodeEditorGutterMarker
	decorations components.CodeEditorDecorations
	bar         [1]components.CodeEditorGutterBar
	mark        [1]components.CodeEditorMarkLayer
	span        [1]text.Span
}

func (s *Editor) syncDebug() {
	d := &s.debug
	if _, composing := s.buffer.Composition(); composing {
		if !d.preedit && (len(d.breakpoints) != 0 || d.execution != 0) {
			d.preeditBase, d.preedit = s.buffer.CommittedString(), true
		}
		return
	}
	edits, revision, ok := s.buffer.LineEditsSince(d.revision, d.edits)
	d.edits, d.revision = edits, revision
	if d.preedit {
		before, after := d.preeditBase, s.buffer.String()
		d.preeditBase, d.preedit = "", false
		if before == after {
			return // cancellation (or a commit of unchanged text)
		}
		// The journal includes transient replacements. Treat composition as
		// one net change so a preedit cannot delete a live breakpoint.
		edit := compositionLineEdit(before, after, edits)
		d.moveBreakpoints(edit)
	} else {
		if !ok {
			// Missing edits make source locations ambiguous. Don't guess.
			d.breakpoints, d.execution = d.breakpoints[:0], 0
			return
		}
		if len(edits) == 0 {
			return
		}
		for _, edit := range edits {
			d.moveBreakpoints(edit)
		}
	}
	d.execution = 0
	for i := range d.breakpoints {
		if d.breakpoints[i].State != BreakpointDisabled {
			d.breakpoints[i].State, d.breakpoints[i].BoundLine = BreakpointPending, 0
		}
	}
}

func compositionLineEdit(before, after string, edits []text.LineEdit) text.LineEdit {
	limit := min(len(before), len(after))
	for _, edit := range edits {
		limit = min(limit, edit.Start)
	}
	start := 0
	for start < limit && before[start] == after[start] {
		start++
	}
	a, b := len(before), len(after)
	for a > start && b > start && before[a-1] == after[b-1] {
		a--
		b--
	}
	return text.LineEdit{
		Line: strings.Count(before[:start], "\n"), AtLineStart: start == 0 || before[start-1] == '\n',
		RemovedLines: strings.Count(before[start:a], "\n"), InsertedLines: strings.Count(after[start:b], "\n"),
	}
}

func (d *debugLines) moveBreakpoints(edit text.LineEdit) {
	if edit.RemovedLines == edit.InsertedLines {
		return
	}
	first, oldTail := edit.Line+1, edit.Line+1+edit.RemovedLines
	newTail := edit.Line + 1 + edit.InsertedLines
	if !edit.AtLineStart {
		first++ // the first line still has its original prefix
	}
	kept := d.breakpoints[:0]
	for _, bp := range d.breakpoints {
		if bp.Line >= first {
			if bp.Line >= oldTail {
				bp.Line += newTail - oldTail
			} else if bp.Line >= newTail {
				continue // the source line was removed
			}
		}
		if len(kept) == 0 || kept[len(kept)-1].Line != bp.Line {
			kept = append(kept, bp)
		}
	}
	d.breakpoints = kept
}

func (s *Editor) caretLine() int {
	return 1 + strings.Count(s.buffer.String()[:s.buffer.ByteOffset(s.buffer.Caret())], "\n")
}

func (s *Editor) toggleBreakpoint(line int) {
	s.syncDebug()
	d := &s.debug
	i, found := d.find(line)
	if found {
		d.breakpoints = slices.Delete(d.breakpoints, i, i+1)
	} else if moved := slices.IndexFunc(d.breakpoints, func(bp Breakpoint) bool { return bp.BoundLine == line }); moved >= 0 {
		d.breakpoints = slices.Delete(d.breakpoints, moved, moved+1)
	} else {
		d.breakpoints = slices.Insert(d.breakpoints, i, Breakpoint{Line: line})
	}
	if s.OnBreakpointsChanged != nil {
		s.OnBreakpointsChanged()
	}
}

func (d *debugLines) find(line int) (int, bool) {
	return slices.BinarySearchFunc(d.breakpoints, line, func(bp Breakpoint, line int) int { return bp.Line - line })
}

// Breakpoints returns the current document's requested source lines and states.
func (s *Editor) Breakpoints() []Breakpoint {
	s.syncDebug()
	return slices.Clone(s.debug.breakpoints)
}

// ProjectBreakpoints replaces the sorted gutter projection without reporting
// a user edit. The workspace owns the definitions, not this backing array.
func (s *Editor) ProjectBreakpoints(points []Breakpoint) {
	s.syncDebug()
	s.debug.breakpoints = append(s.debug.breakpoints[:0], points...)
}

// SetBreakpointState applies an adapter status to an existing requested line.
func (s *Editor) SetBreakpointState(line int, state BreakpointState) bool {
	return s.SetBreakpointBinding(line, line, state)
}

func (s *Editor) SetBreakpointBinding(line, actual int, state BreakpointState) bool {
	s.syncDebug()
	i, ok := s.debug.find(line)
	if !ok || state > BreakpointRejected {
		return false
	}
	bp := Breakpoint{ID: s.debug.breakpoints[i].ID, Line: line, State: state}
	if state == BreakpointVerified && actual != line {
		if actual < 1 || actual > text.LineCount(s.buffer.CommittedString()) {
			bp.State = BreakpointRejected
		} else {
			bp.BoundLine = actual
		}
	}
	s.debug.breakpoints[i] = bp
	return true
}

// SetExecutionLine moves to and marks a one-based paused source line. Zero
// clears the marker on continue/stop. It never changes the document text.
func (s *Editor) SetExecutionLine(line int) bool {
	s.syncDebug()
	if line == 0 {
		s.debug.execution = 0
		return true
	}
	if _, composing := s.buffer.Composition(); composing || line < 1 {
		return false
	}
	value := s.buffer.String()
	if line > text.LineCount(value) {
		return false
	}
	s.debug.execution = line
	offset := text.OffsetAt(value, text.Position{Line: line - 1})
	end := len(value)
	if n := strings.IndexByte(value[offset:], '\n'); n >= 0 {
		end = offset + n
	}
	s.debug.span[0] = text.Span{Start: offset, End: end}
	s.revealOffset(offset, line)
	return true
}

// PreviewExecutionLine exercises the same location path without a debug session.
func (s *Editor) PreviewExecutionLine() {
	if _, composing := s.buffer.Composition(); !composing {
		s.SetExecutionLine(s.caretLine())
	}
}

func (s *Editor) ExecutionLine() int {
	s.syncDebug()
	return s.debug.execution
}
