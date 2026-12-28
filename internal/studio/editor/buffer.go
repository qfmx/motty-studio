package editor

import (
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui/codeeditor"
	"github.com/vivaui/viva/window"
	"motty/internal/studio/document"
)

// Editor owns a text buffer and its presentation. Replacing a document
// constructs a new Editor, so undo and native composition do not cross files.
type Editor struct {
	buffer                *text.Editor
	canvas                codeeditor.Canvas
	code                  components.CodeEditor
	snapshot              components.CodeEditorSnapshot
	debug                 debugLines
	completion            completionState
	diagnostics           diagnosticState
	serviceDiagnostics    diagnosticState
	diagnosticLayers      [4 * severityCount]components.CodeEditorIndicatorLayer
	folds                 components.CodeEditorFoldState
	gutter                gfx.Rect
	gutterLayout          components.CodeEditorGutter
	sourceFocused         bool // last layout had the active window and editor focus
	input                 window.TextInput
	OnDebugKey            func(gfx.KeyEvent) bool
	OnBreakpointsChanged  func()
	OnSourceChanged       func()                       // optional window-thread observer; never does tool I/O
	OnCompletion          func(CompletionRequest) bool // true if an asynchronous provider accepted the request
	OnDefinition          func(CursorSnapshot)
	OnCompletionDismissed func()
	CompletionValid       func() bool // optional provider generation check before applying an item

	lexer   goHighlighter
	colors  syntaxColors
	version document.Version
	format  document.Format
	name    string
}

func NewScratch() *Editor {
	return newEditor("scratch.go", document.Opened{Value: sampleGo, Endings: make([]byte, strings.Count(sampleGo, "\n"))})
}

func NewUntitled() *Editor { return newEditor("Untitled.go", document.Opened{}) }

func Open(opened document.Opened) *Editor {
	return newEditor(filepath.Base(opened.Version.Path()), opened)
}

func newEditor(name string, opened document.Opened) *Editor {
	buffer := text.NewEditor(opened.Value)
	buffer.MoveTo(0, false)
	buffer.TrackLFLabels(opened.Endings, opened.Format.DefaultEnding, keepReplacedEndings)
	buffer.EnableTentativeComposition()
	buffer.SetSavePoint()
	s := &Editor{buffer: buffer, version: opened.Version, format: opened.Format, name: name}
	s.input = window.TextInput{NavigationKeys: true, OnEvent: s.onText}
	s.canvas = codeeditor.Canvas{
		Role: gfx.RoleTextField, Draw: s.drawSource, Key: s.key,
		Pointer: s.pointer, Scroll: s.code.Scroll, Text: s.textInput,
	}
	s.snapshot = components.CodeEditorSnapshot{
		LineNumbers: true, CurrentLine: true, MatchBrackets: true,
		FontSize: 14, TabWidth: 4, ShowCaret: true, ShowIndentGuides: true,
	}
	s.debug.revision = buffer.TrackLineEdits()
	s.configureLanguage()
	return s
}

func keepReplacedEndings(change text.LFLabelReplacement) []byte {
	labels := make([]byte, strings.Count(change.Inserted, "\n"))
	for i := range labels {
		labels[i] = change.Default
	}
	copy(labels, change.Labels)
	return labels
}

func (s *Editor) configureLanguage() {
	s.folds.Reset()
	s.snapshot.Language, s.snapshot.HighlightLine = "text", nil
	options := text.CodeOptions{TabWidth: s.snapshot.TabWidth}
	if strings.EqualFold(filepath.Ext(s.name), ".go") {
		s.snapshot.Language, s.snapshot.HighlightLine = "go", s.highlightLine
		options.HardTabs, options.AutoIndent, options.AutoClose = true, true, true
		options.IndentAfter, options.LineComment = "{[(", "//"
	}
	s.buffer.SetCode(options)
}

func (s *Editor) DiskStamp() document.Stamp { return s.version.Stamp() }
func (s *Editor) Path() string              { return s.version.Path() }
func (s *Editor) Name() string              { return s.name }
func (s *Editor) Text() string              { return s.buffer.CommittedString() }

func (s *Editor) Large() bool { return len(s.Text()) > document.MaxAnalysisBytes }

func (s *Editor) Composing() bool {
	_, composing := s.buffer.Composition()
	return composing
}

func (s *Editor) Dirty() bool {
	return s.Composing() || !s.buffer.AtSavePoint()
}

// Snapshot freezes text, disk identity and line endings on the window thread.
// The immutable result can be encoded and written by a worker.
func (s *Editor) Snapshot() (document.Draft, bool) {
	if _, composing := s.buffer.Composition(); composing {
		return document.Draft{}, false
	}
	endings, ok := s.buffer.LFLabels(nil)
	return document.Draft{Value: s.buffer.String(), Endings: endings, Format: s.format, Base: s.version}, ok
}

func (s *Editor) MarkSaved(version document.Version) {
	s.version = version
	name := filepath.Base(version.Path())
	if s.name != name {
		s.name = name
		s.configureLanguage()
	}
	s.buffer.SetSavePoint()
}

func (s *Editor) textInput(window.TextInputContext) *window.TextInput {
	if s.snapshot.ReadOnly {
		return nil
	}
	s.input.EnterRouting = s.completion.rows > 0
	s.input.State = app.TextStateOf(s.buffer)
	return &s.input
}

var normalNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func (s *Editor) onText(event window.TextEvent) (window.TextState, error) {
	if !s.snapshot.ReadOnly {
		if event.Kind == window.TextInsert || event.Kind == window.TextPaste {
			event.Text = normalNewlines.Replace(event.Text)
		}
		// Keep filtering the local list when ordinary typing extends its word.
		// Native IME events and external results remain on their own lifecycle.
		refresh := s.completion.pending && s.completionCurrent() &&
			event.Kind == window.TextInsert && event.CompositionPhase == text.CompositionNone &&
			!event.HasReplacement && event.Text != "" && strings.IndexFunc(event.Text, func(r rune) bool { return !identifierRune(r) }) < 0
		event.Apply(s.buffer)
		s.sourceChanged()
		if refresh {
			s.completeGo()
		}
	}
	return app.TextStateOf(s.buffer), nil
}

func (s *Editor) sourceChanged() {
	if s.OnSourceChanged != nil {
		s.OnSourceChanged()
	}
}
