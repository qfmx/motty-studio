package editor

import (
	"go/scanner"
	"go/token"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"motty/internal/studio/document"
)

// CompletionRequest is tied to one invocation and one caret in UTF-8 bytes.
// Word covers the whole identifier at the caret, including any suffix.
type CompletionRequest struct {
	Source SourceSnapshot
	Caret  int
	Word   text.Span
	serial uint64
}

// CompletionItem replaces a UTF-8 byte range around the request's caret with
// plain text. Additional edits are applied atomically in the same source.
type CompletionItem struct {
	Label, Detail, InsertText string
	Replace                   text.Span
	Additional                []SourceEdit
}

type SourceEdit struct {
	Span text.Span
	Text string
}

type completionState struct {
	serial  uint64
	pending bool
	stamp   sourceStamp
	caret   int
	items   []CompletionItem
	chosen  int
	rows    int // selectable rows in the last paint, zero when offscreen
}

func (c *completionState) close() {
	c.pending, c.rows = false, 0
	c.stamp = sourceStamp{}
	clear(c.items)
	c.items = c.items[:0]
}

// BeginCompletion starts a new request, retiring any older response. The
// caller invokes it while the editor has focus.
func (s *Editor) BeginCompletion() (CompletionRequest, bool) {
	c := &s.completion
	s.DismissCompletion()
	source, ok := s.SourceSnapshot()
	if !ok || s.snapshot.ReadOnly || s.buffer.Selection().Start != s.buffer.Selection().End {
		return CompletionRequest{}, false
	}
	c.serial++
	c.pending, c.stamp, c.caret = true, source.stamp, s.buffer.ByteOffset(s.buffer.Caret())
	return CompletionRequest{Source: source, Caret: c.caret, Word: identifierAt(source.Value, c.caret), serial: c.serial}, true
}

func (s *Editor) completionCurrent() bool {
	c := &s.completion
	_, composing := s.buffer.Composition()
	selection := s.buffer.Selection()
	return c.pending && !s.snapshot.ReadOnly && !composing && selection.Start == selection.End &&
		c.stamp == s.sourceStamp() && c.caret == s.buffer.ByteOffset(s.buffer.Caret())
}

// ShowCompletions publishes the response to the current request. Invalid edits
// are not offered; responses to older requests or source revisions are ignored.
func (s *Editor) ShowCompletions(request CompletionRequest, items []CompletionItem) bool {
	c := &s.completion
	if request.serial != c.serial || !s.currentSource(request.Source) || !s.completionCurrent() || request.Caret != c.caret {
		return false
	}
	clear(c.items)
	c.items, c.chosen, c.rows = c.items[:0], 0, 0
	value := s.buffer.String()
	for _, item := range items {
		if item.Label == "" || !utf8.ValidString(item.InsertText) || strings.ContainsRune(item.InsertText, 0) || !validSourceSpan(value, item.Replace) ||
			c.caret < item.Replace.Start || c.caret > item.Replace.End {
			continue
		}
		if len(item.Additional) > 0 {
			if _, _, ok := s.completionEdits(item); !ok {
				continue
			}
			item.Additional = slices.Clone(item.Additional)
		}
		c.items = append(c.items, item)
	}
	if len(c.items) == 0 {
		c.close()
	}
	return true
}

func (s *Editor) completeGo() {
	if !s.IsGo() {
		return
	}
	if request, ok := s.BeginCompletion(); ok {
		if s.OnCompletion == nil || !s.OnCompletion(request) {
			s.UseLocalCompletions(request)
		}
	}
}

// UseLocalCompletions keeps basic editing usable if the language service is unavailable.
func (s *Editor) UseLocalCompletions(request CompletionRequest) {
	if s.completionCurrent() && request.serial == s.completion.serial {
		s.ShowCompletions(request, localGoCompletions(request))
	}
}

func (s *Editor) acceptCompletion(index int) bool {
	c := &s.completion
	if index < 0 || index >= len(c.items) || !s.completionCurrent() || (s.CompletionValid != nil && !s.CompletionValid()) {
		s.DismissCompletion()
		return false
	}
	item := c.items[index]
	s.DismissCompletion()
	if len(item.Additional) == 0 {
		insert := normalNewlines.Replace(item.InsertText)
		if len(s.buffer.String())+len(insert)-(item.Replace.End-item.Replace.Start) > document.MaxBytes {
			return false
		}
		s.buffer.ReplaceRange(text.Range{
			Start: s.buffer.RuneIndex(item.Replace.Start), End: s.buffer.RuneIndex(item.Replace.End),
		}, insert)
	} else {
		edits, caret, ok := s.completionEdits(item)
		if !ok || s.buffer.ReplaceRangesWith(edits, text.ReplaceRangesOptions{
			AfterSelection: &text.Range{Start: caret, End: caret}, RequireUndo: true,
		}) != nil {
			return false
		}
	}
	s.sourceChanged()
	s.code.Reveal(s.buffer.ByteOffset(s.buffer.Caret()))
	return true
}

func (s *Editor) completionEdits(item CompletionItem) ([]text.Replacement, int, bool) {
	value := s.buffer.String()
	extra := append(slices.Clone(item.Additional), SourceEdit{item.Replace, item.InsertText})
	slices.SortFunc(extra, func(a, b SourceEdit) int { return a.Span.Start - b.Span.Start })
	edits := make([]text.Replacement, 0, len(extra))
	caret, delta, size, lastStart, lastEnd := 0, 0, len(value), -1, -1
	for _, edit := range extra {
		span := edit.Span
		if !validSourceSpan(value, span) || span.Start <= lastStart || span.Start < lastEnd || !utf8.ValidString(edit.Text) || strings.ContainsRune(edit.Text, 0) {
			return nil, 0, false
		}
		replacement := normalNewlines.Replace(edit.Text)
		a, b := s.buffer.RuneIndex(span.Start), s.buffer.RuneIndex(span.End)
		inserted := utf8.RuneCountInString(replacement)
		edits = append(edits, text.Replacement{Range: text.Range{Start: a, End: b}, Text: replacement})
		if span == item.Replace {
			caret = a + delta + inserted
		}
		delta += inserted - (b - a)
		size += len(replacement) - (span.End - span.Start)
		lastStart, lastEnd = span.Start, span.End
	}
	return edits, caret, size <= document.MaxBytes
}

func (s *Editor) completionKey(event gfx.KeyEvent) bool {
	c := &s.completion
	if event.Modifiers != 0 || !s.completionCurrent() {
		return false
	}
	if event.Key == gfx.KeyEscape {
		s.DismissCompletion()
		return true
	}
	if c.rows == 0 {
		return false
	}
	switch event.Key {
	case gfx.KeyUp:
		c.chosen = (c.chosen + len(c.items) - 1) % len(c.items)
	case gfx.KeyDown:
		c.chosen = (c.chosen + 1) % len(c.items)
	case gfx.KeyEnter, gfx.KeyTab:
		if !event.Repeat {
			s.acceptCompletion(c.chosen)
		}
	default:
		return false
	}
	return true
}

// DismissCompletion retires the popup and any pending response on focus loss.
func (s *Editor) DismissCompletion() bool {
	wasOpen := s.completion.pending
	s.completion.close()
	if wasOpen && s.OnCompletionDismissed != nil {
		s.OnCompletionDismissed()
	}
	return wasOpen
}

func identifierRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func identifierAt(value string, caret int) text.Span {
	start, end := caret, caret
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(value[:start])
		if !identifierRune(r) {
			break
		}
		start -= n
	}
	for end < len(value) {
		r, n := utf8.DecodeRuneInString(value[end:])
		if !identifierRune(r) {
			break
		}
		end += n
	}
	return text.Span{Start: start, End: end}
}

const maxLocalCompletions = 64

// This lexical provider intentionally does not claim type/member information.
// The same request and presentation can take results from gopls later.
func localGoCompletions(request CompletionRequest) []CompletionItem {
	value := request.Source.Value
	if len(value) > maxHighlightBytes {
		return nil
	}
	prefix := value[request.Word.Start:request.Caret]
	word := value[request.Word.Start:request.Word.End]
	seen := make(map[string]string)
	add := func(name, detail string) {
		if name != word && name != "_" && strings.HasPrefix(name, prefix) && seen[name] == "" {
			seen[name] = detail
		}
	}
	for _, name := range strings.Fields("break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var") {
		add(name, "keyword")
	}
	for _, name := range strings.Fields("append bool byte cap clear close complex complex64 complex128 copy delete error false float32 float64 imag int int8 int16 int32 int64 len make max min new nil panic print println real recover rune string true uint uint8 uint16 uint32 uint64 uintptr any comparable iota") {
		add(name, "built-in")
	}
	file := token.NewFileSet().AddFile("source.go", -1, len(value))
	var lex scanner.Scanner
	lex.Init(file, []byte(value), nil, 0)
	for {
		_, kind, literal := lex.Scan()
		if kind == token.EOF {
			break
		}
		if kind == token.IDENT {
			add(literal, "document")
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	slices.Sort(names)
	names = names[:min(maxLocalCompletions, len(names))]
	items := make([]CompletionItem, 0, len(names))
	for _, name := range names {
		items = append(items, CompletionItem{Label: name, Detail: seen[name], InsertText: name, Replace: request.Word})
	}
	return items
}
