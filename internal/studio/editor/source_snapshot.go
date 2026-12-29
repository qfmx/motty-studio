package editor

import (
	"unicode/utf8"

	"github.com/vivaui/viva/text"
)

// SourceSnapshot is immutable source for a completion or diagnostic provider.
// Obtain it and publish results on the window thread; Value can be read by a
// worker. A document instance and revision are both required to apply results.
type SourceSnapshot struct {
	Value string
	owner *Document
	stamp sourceStamp
}

// Revision advances when the editor's mutation journal records a change.
func (s SourceSnapshot) Revision() uint64 { return s.stamp.revision }

type sourceStamp struct {
	journal  uint64 // invalidate replies across even a canceled preedit
	revision uint64
	path     string
}

func (s *Document) sourceStamp() sourceStamp {
	return sourceStamp{revision: s.Revision(), journal: s.journal, path: s.Path()}
}

// SourceSnapshot reports no source while native IME preedit is active.
func (s *Document) SourceSnapshot() (SourceSnapshot, bool) {
	if _, composing := s.buffer.Composition(); composing {
		return SourceSnapshot{}, false
	}
	return SourceSnapshot{Value: s.buffer.String(), owner: s, stamp: s.sourceStamp()}, true
}

func (s *Editor) currentSource(source SourceSnapshot) bool {
	_, composing := s.buffer.Composition()
	return !composing && source.owner == s.Document && source.stamp == s.sourceStamp()
}

func validSourceSpan(value string, span text.Span) bool {
	return span.Start >= 0 && span.Start <= span.End && span.End <= len(value) &&
		(span.Start == len(value) || utf8.RuneStart(value[span.Start])) &&
		(span.End == len(value) || utf8.RuneStart(value[span.End]))
}

// CursorSnapshot is a committed source revision and its unselected caret.
type CursorSnapshot struct {
	Source SourceSnapshot
	Offset int
}

func (s *Editor) CursorSnapshot() (CursorSnapshot, bool) {
	source, ok := s.SourceSnapshot()
	sel := s.selection
	if s.active == s {
		sel = s.buffer.Selection()
	}
	if !ok || s.snapshot.ReadOnly || sel.Start != sel.End {
		return CursorSnapshot{}, false
	}
	return CursorSnapshot{source, s.buffer.ByteOffset(sel.End)}, true
}

func (s *Editor) MatchesCursor(cursor CursorSnapshot) bool {
	current, ok := s.CursorSnapshot()
	return ok && s.sourceFocused && current.Offset == cursor.Offset && s.currentSource(cursor.Source)
}

// RevealSource jumps to an offset only if the source snapshot is still live.
func (s *Editor) RevealSource(source SourceSnapshot, offset int) bool {
	if s.active != s || s.snapshot.ReadOnly || !s.currentSource(source) || !validSourceSpan(source.Value, text.Span{Start: offset, End: offset}) {
		return false
	}
	s.revealOffset(offset, text.PositionAt(source.Value, offset).Line+1)
	return true
}

// SelectedSource returns only committed text for the evaluation form.
func (s *Editor) SelectedSource() string {
	source, ok := s.SourceSnapshot()
	if !ok {
		return ""
	}
	sel := s.selection
	if s.active == s {
		sel = s.buffer.Selection()
	}
	a, b := s.buffer.ByteOffset(sel.Start), s.buffer.ByteOffset(sel.End)
	if max(a, b)-min(a, b) > 2048 {
		return ""
	}
	return source.Value[min(a, b):max(a, b)]
}
