package editor

import "testing"

func TestEditorPreferencesSurviveLanguageConfiguration(t *testing.T) {
	e := NewScratch()
	buf := e.buffer
	text := e.Text()
	e.SetDisplay(18, 2, false, false)
	e.configureLanguage()
	options, ok := e.buffer.Code()
	if !ok || !options.HardTabs || options.TabWidth != 2 || e.snapshot.FontSize != 18 || e.snapshot.TabWidth != 2 || e.snapshot.ShowIndentGuides || e.snapshot.CurrentLine {
		t.Fatal("display and Go editing options diverged")
	}
	if buf != e.buffer || text != e.Text() || e.Dirty() {
		t.Fatal("settings changed the document")
	}
}
