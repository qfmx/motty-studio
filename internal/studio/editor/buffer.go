package editor

import (
	"bytes"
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

// Document owns Viva's only text and undo store. Views borrow the live
// selection one at a time; detaching the last view does not drop the history.
type Document struct {
	diagnostics, serviceDiagnostics diagnosticState
	buffer                          *text.Editor
	version                         document.Version
	format                          document.Format
	name                            string
	active                          *Editor
	revision, journal               uint64
	preedit                         bool
	before                          string
	late                            *document.Draft
	checked                         uint64
}

type Editor struct {
	EmptyHints []EmptyHint
	*Document
	selection     text.Range
	restoreScroll *Position
	detachedStart int
	detachedEnd   int
	detachedRev   uint64
	OnActivate    func()
	OnFindKey     func(gfx.KeyEvent) bool
	languageName  string
	canvas        codeeditor.Canvas
	code          components.CodeEditor
	snapshot      components.CodeEditorSnapshot
	debug         debugLines
	completion    completionState

	diagnosticLayers      [4 * severityCount]components.CodeEditorIndicatorLayer
	folds                 components.CodeEditorFoldState
	gutter                gfx.Rect
	gutterLayout          components.CodeEditorGutter
	sourceFocused         bool // last layout had the active window and editor focus
	input                 window.TextInput
	OnDebugKey            func(gfx.KeyEvent) bool
	OnBreakpointsChanged  func()
	OnEditBreakpoint      func(line int)
	OnSourceChanged       func()                       // optional window-thread observer; never does tool I/O
	OnCompletion          func(CompletionRequest) bool // true if an asynchronous provider accepted the request
	OnDefinition          func(CursorSnapshot)
	OnCompletionDismissed func()
	CompletionValid       func() bool // optional provider generation check before applying an item

	lexer  goHighlighter
	colors syntaxColors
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
	d := &Document{buffer: buffer, version: opened.Version, format: opened.Format, name: name}
	buffer.TrackEdits()
	return d.NewView()
}

func (d *Document) NewView() *Editor {
	s := &Editor{Document: d}
	s.input = window.TextInput{NavigationKeys: true, OnEvent: s.onText}
	s.canvas = codeeditor.Canvas{
		Role: gfx.RoleTextField, Draw: s.drawSource, Key: s.key,
		Pointer: s.pointer, Scroll: s.code.Scroll, Text: s.textInput,
	}
	s.snapshot = components.CodeEditorSnapshot{
		LineNumbers: true, CurrentLine: true, MatchBrackets: true,
		FontSize: 14, TabWidth: 4, ShowCaret: true, ShowIndentGuides: true,
	}
	s.captureSelection()
	s.debug.revision = d.buffer.TrackLineEdits()
	if d.active == nil {
		s.Activate()
	}
	return s
}

// Activate exchanges selection (including direction), not text. Native IME
// must finish in its original view, never commit into the next one.
func (s *Editor) Activate() bool {
	if s.active == s {
		return true
	}
	if s.active != nil && !s.active.Detach() {
		return false
	}
	s.followEdits()
	s.active = s
	s.snapshot.ReadOnly = false // discard the prior frame’s transient operation lock
	s.buffer.SetSelection(s.selection)
	if s.languageName != s.name {
		s.configureLanguage()
	}
	return true
}

func (s *Editor) Detach() bool {
	if s.active != s {
		return true
	}
	if s.Composing() {
		return false
	}
	s.DismissCompletion()
	s.sourceFocused = false
	s.selection = s.buffer.Selection()
	if s.buffer.Caret() == s.selection.Start {
		s.selection.Start, s.selection.End = s.selection.End, s.selection.Start
	}
	s.captureSelection()
	s.buffer.BreakUndoGroup()
	s.active = nil
	return true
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
	s.languageName = s.name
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

func (s *Document) DiskStamp() document.Stamp { return s.version.Stamp() }
func (s *Document) Path() string              { return s.version.Path() }
func (s *Document) Name() string              { return s.name }
func (s *Document) Text() string              { return s.buffer.CommittedString() }

func (s *Document) Large() bool { return len(s.Text()) > document.MaxAnalysisBytes }

func (s *Document) Composing() bool {
	_, composing := s.buffer.Composition()
	return composing
}

// Revision counts committed mutations. Viva also journals tentative IME
// replacements and their rollback; neither is a source revision.
func (s *Document) Revision() uint64 {
	raw := s.buffer.TrackEdits()
	if s.Composing() {
		if !s.preedit {
			s.before, s.preedit = s.Text(), true
		}
	} else if s.preedit {
		if s.before != s.Text() {
			s.revision++
		}
		s.before, s.preedit = "", false
	} else {
		s.revision += raw - s.journal
	}
	s.journal = raw
	return s.revision
}

func (s *Document) Dirty() bool {
	rev := s.Revision()
	if s.Composing() {
		return true
	}
	// Viva can mark only the current undo boundary. For an older completed
	// write ignore its obsolete save point until undo reaches the saved bytes.
	if s.late != nil {
		if s.checked == rev {
			return true
		}
		s.checked = rev
		if s.Text() != s.late.Value {
			return true
		}
		labels, ok := s.buffer.LFLabels(nil)
		if !ok || !bytes.Equal(labels, s.late.Endings) {
			return true
		}
		s.buffer.SetSavePoint()
		s.late = nil
	}
	return !s.buffer.AtSavePoint()
}

// Snapshot freezes text, disk identity and line endings on the window thread.
// The immutable result can be encoded and written by a worker.
func (s *Document) Snapshot() (document.Draft, bool) {
	if _, composing := s.buffer.Composition(); composing {
		return document.Draft{}, false
	}
	endings, ok := s.buffer.LFLabels(nil)
	return document.Draft{Value: s.buffer.String(), Endings: endings, Format: s.format, Base: s.version}, ok
}

func (s *Document) Freeze() (document.Draft, uint64, bool) {
	draft, ok := s.Snapshot()
	if ok {
		s.buffer.BreakUndoGroup()
	}
	return draft, s.Revision(), ok
}

func (s *Document) Base() document.Version { return s.version }

func (s *Document) MarkSaved(version document.Version, draft document.Draft, revision uint64) {
	s.version = version
	name := filepath.Base(version.Path())
	if s.name != name {
		s.name = name
		if s.active != nil {
			s.active.configureLanguage()
		}
	}
	s.late = nil
	if s.Revision() == revision && !s.Composing() {
		s.buffer.SetSavePoint()
		return
	}
	draft.Base = document.Version{}
	s.late, s.checked = &draft, ^uint64(0)
}

func (s *Editor) textInput(window.TextInputContext) *window.TextInput {
	if s.active != s || s.snapshot.ReadOnly {
		return nil
	}
	s.input.EnterRouting = s.completion.rows > 0
	s.input.State = app.TextStateOf(s.buffer)
	return &s.input
}

var normalNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func (s *Editor) onText(event window.TextEvent) (window.TextState, error) {
	if s.active == s && !s.snapshot.ReadOnly {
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
	s.Revision()
	if s.OnSourceChanged != nil {
		s.OnSourceChanged()
	}
}

func (s *Document) Relocate(path string) {
	s.version = s.version.Relocated(path)
	s.name = filepath.Base(path)
	if s.active != nil {
		s.active.configureLanguage()
	}
}
