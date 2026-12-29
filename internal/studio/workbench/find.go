package workbench

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/editor"
	"motty/internal/workbench/icons"
)

type query struct {
	Pattern           string
	Case, Word, Regex bool
}

func (q query) compile() (*regexp.Regexp, error) {
	p := q.Pattern
	if !q.Regex {
		p = regexp.QuoteMeta(p)
	}
	if !q.Case {
		p = "(?i)" + p
	}
	return regexp.Compile("(?m)" + p)
}

func wordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

func (q query) matches(re *regexp.Regexp, s string, limit int) [][]int {
	if q.Pattern == "" {
		return nil
	}
	m := re.FindAllStringSubmatchIndex(s, limit)
	if !q.Word {
		return m
	}
	out := m[:0]
	for _, v := range m {
		before, _ := utf8.DecodeLastRuneInString(s[:v[0]])
		after, _ := utf8.DecodeRuneInString(s[v[1]:])
		if !wordRune(before) && !wordRune(after) {
			out = append(out, v)
		}
	}
	return out
}

type findBar struct {
	query
	open, focus, replace, selection bool
	with                            string
	start, end                      int
	entry                           *openDocument
	cache                           query
	source                          string
	lo, hi                          int
	re                              *regexp.Regexp
	matches                         [][]int
	index                           int
	message                         string
}

func (w *Workbench) startFind(replace bool) {
	b := &w.finder
	b.open = true
	b.focus = true
	b.replace = replace
	b.selection = false
	b.entry = w.openDocument
	p := w.doc.Position()
	b.start, b.end = min(p.Anchor, p.Caret), max(p.Anchor, p.Caret)
	if b.end > b.start {
		b.Pattern = w.doc.Text()[b.start:b.end]
	}
	b.index = -1
	w.DismissCompletion()
}

func (w *Workbench) findMatches() {
	b := &w.finder
	if b.entry != w.openDocument {
		b.entry = w.openDocument
		b.selection = false
		b.start, b.end = 0, 0
		b.index = -1
	}
	s := w.doc.Text()
	lo, hi := 0, len(s)
	if b.selection {
		lo, hi = min(b.start, len(s)), min(b.end, len(s))
	}
	if b.source == s && b.cache == b.query && b.lo == lo && b.hi == hi && b.re != nil {
		return
	}
	b.lo, b.hi, b.source, b.cache = lo, hi, s, b.query
	b.matches = nil
	b.index = -1
	b.message = ""
	re, err := b.compile()
	b.re = re
	if err != nil {
		b.message = err.Error()
		return
	}
	if b.Word && len(re.FindAllStringIndex(s[lo:hi], 100001)) > 100000 {
		b.message = "Too many results; narrow the search"
		return
	}
	b.matches = b.query.matches(re, s[lo:hi], 100001)
	if len(b.matches) > 100000 {
		b.message = "Too many results; narrow the search"
		b.matches = nil
	}
}

func (w *Workbench) findStep(step int) {
	w.findMatches()
	b := &w.finder
	n := len(b.matches)
	if n == 0 {
		return
	}
	if b.index < 0 {
		p := w.doc.Position().Caret
		b.index = 0
		if step > 0 {
			for i, m := range b.matches {
				if m[0]+b.lo >= p {
					b.index = i
					break
				}
			}
		} else {
			b.index = n - 1
			for i := n - 1; i >= 0; i-- {
				if b.matches[i][0]+b.lo < p {
					b.index = i
					break
				}
			}
		}
	} else {
		b.index = (b.index + step + n) % n
	}
	m := b.matches[b.index]
	w.doc.SelectBytes(b.lo+m[0], b.lo+m[1])
}

func (w *Workbench) replaceMatches(all bool) {
	w.findMatches()
	b := &w.finder
	if len(b.matches) == 0 || w.files.busy || w.files.batch != nil {
		return
	}
	matches := b.matches
	if !all {
		if b.index < 0 {
			w.findStep(1)
		}
		matches = matches[b.index : b.index+1]
	}
	edits := make([]editor.Replacement, 0, len(matches))
	delta := 0
	for _, m := range matches {
		value := b.with
		if b.Regex {
			value = string(b.re.ExpandString(nil, b.with, b.source[b.lo:b.hi], m))
		}
		delta += len(value) - (m[1] - m[0])
		if delta > 16<<20 {
			b.message = "Replacement too large"
			return
		}
		edits = append(edits, editor.Replacement{Start: b.lo + m[0], End: b.lo + m[1], Text: value})
	}
	if err := w.doc.Replace(b.source, edits); err != nil {
		b.message = err.Error()
		return
	}
	if b.selection {
		b.end = min(len(w.doc.Text()), max(b.start, b.end+delta))
	}
	b.index = -1
	b.re = nil
}

func (q *query) options() {
	ui.Checkbox(&q.Case, "Case")
	ui.Checkbox(&q.Word, "Word")
	ui.Checkbox(&q.Regex, "Regex")
}

func (w *Workbench) findKey(e gfx.KeyEvent) bool {
	if !w.finder.open || e.Release || w.doc.Composing() {
		return false
	}
	switch e.Key {
	case gfx.KeyEscape:
		w.finder.open = false
		w.focusNext = editorPane
	case gfx.KeyF3:
		if e.Modifiers == ui.Shift {
			w.findStep(-1)
		} else {
			w.findStep(1)
		}
	default:
		return false
	}
	return true
}

func (w *Workbench) findFieldKey(e gfx.KeyEvent) gfx.EventResult {
	if e.Key == gfx.KeyEnter {
		e.Key = gfx.KeyF3
	}
	ok := w.findKey(e)
	return gfx.EventResult{Handled: ok, Repaint: ok}
}

func (w *Workbench) findView() {
	b := &w.finder
	if !b.open {
		return
	}
	w.findMatches()
	ui.Column().FillWidth().PadX(6).Children(func() {
		ui.Row().Height(32).Gap(5).Items(ui.Center).Children(func() {
			field := ui.TextField(&b.Pattern, "Find text", "Find").Icon(icons.Search).OnKey(w.findFieldKey).Grow(1).MinWidth(50).Height(28)
			if b.focus {
				field.RequestFocus()
				b.focus = false
			}
			if field.Changed() {
				w.findMatches()
				w.findStep(1)
			}
			label := fmt.Sprintf("%d/%d", b.index+1, len(b.matches))
			if b.message != "" {
				label = b.message
			}
			ui.Text(label).MaxWidth(130).Ellipsis().EllipsisTooltip(true)
			for _, a := range []struct {
				name  string
				delta int
			}{{"↑", -1}, {"↓", 1}} {
				icon := icons.ChevronDown
				if a.delta < 0 {
					icon = icons.ChevronUp
				}
				if toolIconButton(a.name, icon, len(b.matches) == 0) {
					w.findStep(a.delta)
				}
			}
			if toolIconButton("Close find", icons.X, false) || ui.Shortcut(0, "escape") {
				b.open = false
				w.focusNext = editorPane
			}
		})
		ui.Row().Height(30).Gap(5).Items(ui.Center).Children(func() {
			b.options()
			if b.end > b.start {
				ui.Checkbox(&b.selection, "Selection")
			}
			ui.Checkbox(&b.replace, "Replace")
		})
		if b.replace {
			ui.Row().Height(32).Children(func() {
				ui.TextField(&b.with, "Replacement", "Replace with").OnKey(w.findFieldKey).Height(28).Grow(1)
				if ui.Button("Replace one").Small().Clicked() {
					w.replaceMatches(false)
				}
				if ui.Button("All").Small().Clicked() {
					w.replaceMatches(true)
				}
			})
		}
	})
}

func fuzzy(s, q string) bool {
	r := []rune(strings.ToLower(q))
	for _, c := range strings.ToLower(s) {
		if len(r) == 0 {
			break
		}
		if c == r[0] {
			r = r[1:]
		}
	}
	return len(r) == 0
}
