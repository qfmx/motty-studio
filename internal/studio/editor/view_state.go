package editor

import (
	"github.com/vivaui/viva/text"
	"motty/internal/studio/document"
)

// Positions are UTF-8 byte offsets, like Viva's edit journal. Keep the
// direction of the selection and translate both ends in detached views.
type Position struct {
	Anchor, Caret int
	X, Y          float32
}

func (s *Editor) captureSelection() {
	s.detachedStart = s.buffer.ByteOffset(s.selection.Start)
	s.detachedEnd = s.buffer.ByteOffset(s.selection.End)
	s.detachedRev = s.buffer.TrackEdits()
}

func (s *Editor) followEdits() {
	if s.active == s || s.Composing() {
		return
	}
	edits, rev, _ := s.buffer.EditsSince(s.detachedRev, nil)
	for _, e := range edits {
		for _, p := range []*int{&s.detachedStart, &s.detachedEnd} {
			if *p >= e.Start+e.Removed {
				*p += e.Inserted - e.Removed
			} else if *p > e.Start {
				*p = e.Start + e.Inserted
			}
		}
	}
	s.detachedRev = rev
	s.selection = text.Range{Start: s.buffer.RuneIndex(s.detachedStart), End: s.buffer.RuneIndex(s.detachedEnd)}
}

func (s *Editor) Position() Position {
	s.followEdits()
	p := Position{s.detachedStart, s.detachedEnd, s.code.ScrollX(), s.code.ScrollY()}
	if pos := s.restoreScroll; pos != nil {
		p.X, p.Y = pos.X, pos.Y
	}
	if s.active == s {
		r := s.buffer.Selection()
		p.Anchor = s.buffer.ByteOffset(r.Start)
		p.Caret = s.buffer.ByteOffset(r.End)
		if s.buffer.Caret() == r.Start {
			p.Anchor, p.Caret = p.Caret, p.Anchor
		}
	}
	return p
}

func (s *Editor) Restore(p Position) {
	s.selection = text.Range{Start: s.buffer.RuneIndex(p.Anchor), End: s.buffer.RuneIndex(p.Caret)}
	s.captureSelection()
	if s.active == s {
		s.buffer.SetSelection(s.selection)
	}
	// The code canvas only learns the scroll bounds on its first paint.
	s.restoreScroll = &p
}

func (s *Editor) SelectBytes(start, end int) {
	if s.active == s && !s.Composing() {
		s.buffer.SetSelection(text.Range{Start: s.buffer.RuneIndex(start), End: s.buffer.RuneIndex(end)})
		s.code.Reveal(end)
	}
}

// RestoreDraft starts with a separate, unsaved undo unit. The caller may
// provide a verified disk baseline or leave it empty to force Save As.
func (s *Editor) RestoreDraft(d document.Draft) {
	s.buffer.ReplaceRange(text.Range{Start: 0, End: s.buffer.RuneCount()}, d.Value)
	s.buffer.SetLFLabels(d.Endings, d.Format.DefaultEnding)
	s.format = d.Format
	s.sourceChanged()
}
