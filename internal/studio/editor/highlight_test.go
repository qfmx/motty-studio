package editor

import (
	"slices"
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
)

func TestGoHighlightKeepsByteRangesAcrossUnicodeAndCRLF(t *testing.T) {
	const source = "package main\r\n/* 中文\r\nfunc */ var 名 = `甲\r\n乙`\r\nvar 数 = 42\r\n"
	s := NewScratch()
	s.buffer.MoveTo(0, false)
	s.buffer.MoveTo(s.buffer.RuneCount(), true)
	s.buffer.Paste(source)
	theme := gfx.LightTheme()
	s.colors = editorColors(&theme)

	var got []string
	for i, line := range strings.Split(source, "\n") {
		for _, run := range s.highlightLine("go", i, line, nil) {
			if run.Start < 0 || run.End > len(line) || run.Start >= run.End {
				t.Fatalf("invalid byte interval on line %d: %+v", i, run)
			}
			got = append(got, line[run.Start:run.End])
		}
	}
	want := []string{"package", "/* 中文\r", "func */", "var", "`甲\r", "乙`", "var", "42"}
	if !slices.Equal(got, want) {
		t.Fatalf("highlighted text = %q, want %q", got, want)
	}
}

func TestGoHighlighterDoesNotScanPastScratchLimit(t *testing.T) {
	var h goHighlighter
	h.update("package main")
	if len(h.spans) == 0 {
		t.Fatal("small source was not highlighted")
	}
	h.update(strings.Repeat("a", maxHighlightBytes+1))
	if len(h.spans) != 0 || len(h.lines) != 0 {
		t.Fatal("large source retained stale syntax or was scanned")
	}
	h.update("func main() {}")
	if len(h.spans) == 0 {
		t.Fatal("highlighting did not resume for a smaller buffer")
	}
}
