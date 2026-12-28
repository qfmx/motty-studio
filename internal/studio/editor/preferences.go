package editor

// SetDisplay adjusts the existing document in place. Never replace its text,
// undo history, selection or fold state when applying an editor preference.
func (s *Editor) SetDisplay(size, tabWidth int, guides, currentLine bool) {
	if s.snapshot.FontSize != float32(size) {
		s.zoom(float32(size) - s.snapshot.FontSize)
	}
	s.snapshot.ShowIndentGuides = guides
	s.snapshot.CurrentLine = currentLine
	s.snapshot.TabWidth = tabWidth
	options, _ := s.buffer.Code()
	options.TabWidth = tabWidth
	s.buffer.SetCode(options)
}
