package editor

import (
	"go/scanner"
	"go/token"
	"slices"
	"sort"
	"strings"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
)

type syntaxKind uint8

const (
	plain syntaxKind = iota
	keyword
	literal
	number
	function
	builtin
	comment
)

type syntaxColors [comment + 1]gfx.Color

func editorColors(theme *gfx.Theme) syntaxColors {
	colors := syntaxColors{comment: theme.MutedForeground, function: gfx.RGB24(0x2156ac), builtin: gfx.RGB24(0x7935a8)}
	if theme.Background.Red >= 0.5 {
		colors[keyword], colors[literal], colors[number] = gfx.RGB(117, 45, 145), gfx.RGB(0, 105, 78), gfx.RGB(142, 74, 0)
	} else {
		colors[keyword], colors[literal], colors[number] = gfx.RGB24(0xcf8e6d), gfx.RGB24(0x6aab73), gfx.RGB24(0x2aacb8)
		colors[comment] = gfx.RGB24(0x8b909b)
		colors[function] = gfx.RGB24(0x56a8f5)
		colors[builtin] = gfx.RGB24(0xc69ddf)
	}
	return colors
}

type syntaxSpan struct {
	start, end int // UTF-8 byte offsets in the whole buffer
	kind       syntaxKind
}

// Bound work in this scratch editor. Large document highlighting is a later
// task; text remains editable beyond this limit, just without syntax colors.
const maxHighlightBytes = 128 << 10

type goHighlighter struct {
	value string
	lines []int
	spans []syntaxSpan
	folds []components.CodeEditorFoldRange
}

func (h *goHighlighter) update(value string) {
	if h.value == value {
		return
	}
	h.value, h.lines, h.spans, h.folds = value, nil, h.spans[:0], h.folds[:0]
	if len(value) > maxHighlightBytes {
		return
	}
	file := token.NewFileSet().AddFile("scratch.go", -1, len(value))
	var lex scanner.Scanner
	lex.Init(file, []byte(value), nil, scanner.ScanComments)
	var nesting [8]int
	openings := nesting[:0]
	for {
		pos, tok, lit := lex.Scan()
		if tok == token.EOF {
			break
		}
		kind := plain
		switch {
		case tok.IsKeyword():
			kind = keyword
		case tok == token.STRING || tok == token.CHAR:
			kind = literal
		case tok == token.INT || tok == token.FLOAT || tok == token.IMAG:
			kind = number
		case tok == token.IDENT:
			end := file.Offset(pos) + len(lit)
			if end < len(value) && value[end] == '(' {
				kind = function
			} else {
				switch lit {
				case "string", "int", "bool", "byte", "error", "rune", "nil", "true", "false", "any", "float64", "uint", "int64":
					kind = builtin
				}
			}
		case tok == token.COMMENT:
			kind = comment
		}
		// Use physical lines even when a Go //line directive changes the
		// compiler's reported positions. The scanner ignores braces in strings
		// and comments, including unfinished literals while editing.
		switch tok {
		case token.LBRACE:
			openings = append(openings, file.PositionFor(pos, false).Line-1)
		case token.RBRACE:
			if n := len(openings); n > 0 {
				header, last := openings[n-1], file.PositionFor(pos, false).Line-1
				openings = openings[:n-1]
				if last > header {
					h.folds = append(h.folds, components.CodeEditorFoldRange{Header: header, LastLine: last})
				}
			}
		}
		if kind != plain {
			start := file.Offset(pos)
			end := tokenEnd(value, start, tok, lit)
			if end > start {
				h.spans = append(h.spans, syntaxSpan{start, end, kind})
			}
		}
	}
	h.lines = file.Lines()
	slices.SortFunc(h.folds, func(a, b components.CodeEditorFoldRange) int {
		if a.Header != b.Header {
			return a.Header - b.Header
		}
		return b.LastLine - a.LastLine // keep the outermost block at a shared header
	})
	h.folds = slices.CompactFunc(h.folds, func(a, b components.CodeEditorFoldRange) bool { return a.Header == b.Header })
}

func (h *goHighlighter) foldRanges(value string) []components.CodeEditorFoldRange {
	h.update(value)
	// The fold state may refer to this result while highlighting an IME
	// preedit against a different buffer, so give it its own ranges.
	return slices.Clone(h.folds)
}

func tokenEnd(value string, start int, tok token.Token, lit string) int {
	// go/scanner strips some CR bytes from these literals. Use the source
	// delimiters for byte-accurate highlights, including unfinished tokens.
	source := value[start:]
	switch {
	case tok == token.COMMENT && strings.HasPrefix(source, "//"):
		if n := strings.IndexByte(source, '\n'); n >= 0 {
			return start + n
		}
		return len(value)
	case tok == token.COMMENT && strings.HasPrefix(source, "/*"):
		if n := strings.Index(source[2:], "*/"); n >= 0 {
			return start + 2 + n + 2
		}
		return len(value)
	case tok == token.STRING && strings.HasPrefix(source, "`"):
		if n := strings.IndexByte(source[1:], '`'); n >= 0 {
			return start + 1 + n + 1
		}
		return len(value)
	}
	return min(len(value), start+len(lit))
}

func (s *Editor) highlightLine(_ string, index int, line string, dst []components.CodeEditorRun) []components.CodeEditorRun {
	s.lexer.update(s.buffer.String())
	if index < 0 || index >= len(s.lexer.lines) || line == "" {
		return dst
	}
	start := s.lexer.lines[index]
	end := start + len(line)
	i := sort.Search(len(s.lexer.spans), func(i int) bool { return s.lexer.spans[i].end > start })
	for _, span := range s.lexer.spans[i:] {
		if span.start >= end {
			break
		}
		dst = append(dst, components.CodeEditorRun{
			Start: max(span.start, start) - start,
			End:   min(span.end, end) - start,
			Color: s.colors[span.kind], Italic: span.kind == comment,
		})
	}
	return dst
}
