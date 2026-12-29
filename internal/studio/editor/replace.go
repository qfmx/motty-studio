package editor

import (
	"errors"

	"github.com/vivaui/viva/text"
)

type Replacement struct {
	Start, End int
	Text       string
}

func (s *Editor) Replace(source string, edits []Replacement) error {
	if s.active != s || s.Composing() || s.Text() != source {
		return errors.New("document changed; repeat search")
	}
	batch := make([]text.Replacement, len(edits))
	for i, e := range edits {
		if !validSourceSpan(source, text.Span{Start: e.Start, End: e.End}) {
			return errors.New("invalid match")
		}
		batch[i] = text.Replacement{Range: text.Range{Start: s.buffer.RuneIndex(e.Start), End: s.buffer.RuneIndex(e.End)}, Text: normalNewlines.Replace(e.Text)}
	}
	if err := s.buffer.ReplaceRangesWith(batch, text.ReplaceRangesOptions{RequireUndo: true}); err != nil {
		return err
	}
	s.sourceChanged()
	return nil
}
