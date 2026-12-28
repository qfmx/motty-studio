package lsp

import (
	"strings"
	"testing"
)

func TestUnicodePositionRoundTrips(t *testing.T) {
	value := "中🙂e\u0301\r\n甲\r乙\n"
	for offset := 0; offset <= len(value); offset++ {
		for _, enc := range []Encoding{UTF8, UTF16} {
			p, err := PositionAt(value, offset, enc)
			if !boundary(value, offset) {
				if err == nil {
					t.Fatalf("accepted split rune or CRLF at byte %d", offset)
				}
				continue
			}
			off, back := OffsetAt(value, p, enc)
			if err != nil || back != nil || off != offset {
				t.Fatalf("%v byte %d → %v → %d: %v %v", enc, offset, p, off, err, back)
			}
		}
	}
	if p, _ := PositionAt(value, len("中🙂"), UTF16); p != (Position{0, 3}) {
		t.Fatalf("UTF-16 position = %v", p)
	}
	if _, err := OffsetAt(value, Position{0, 2}, UTF16); err == nil {
		t.Fatal("position inside surrogate pair accepted")
	}
	if off, err := OffsetAt(value, Position{0, 99}, UTF8); err != nil || off != strings.IndexRune(value, '\r') {
		t.Fatalf("column beyond line: %d, %v", off, err)
	}
}

func TestIncrementalChangeKeepsUnicodeAndLineBoundaries(t *testing.T) {
	for _, values := range [][2]string{
		{"开始🙂\r\n第2行\nend", "开始🙃\r\n新行\nend"}, {"a\r\nb", "a\nb"},
		{"a\nb", "a\r\nb"}, {"🙂suffix", "🙃suffix"}, {"", "中文"}, {"中文", ""},
		{"a\r\n", "a\r"}, {"a\r\nend", "a\rX\nend"},
	} {
		a, b := values[0], values[1]
		for _, enc := range []Encoding{UTF8, UTF16} {
			change := incrementalChange(a, b, enc)
			start, e1 := OffsetAt(a, change.Range.Start, enc)
			end, e2 := OffsetAt(a, change.Range.End, enc)
			if e1 != nil || e2 != nil || a[:start]+change.Text+a[end:] != b {
				t.Fatalf("%v: replacing %q with %+v did not produce %q", enc, a, change, b)
			}
		}
	}
}

func TestFileURIWithWindowsDriveUNCAndEscaping(t *testing.T) {
	for _, tc := range []struct {
		path, uri string
		windows   bool
	}{
		{"c:/My Go/中文 #100%.go", "file:///C:/My%20Go/%E4%B8%AD%E6%96%87%20%23100%25.go", true},
		{"//server/share/a b.go", "file://server/share/a%20b.go", true},
		{"/a b/x?y.go", "file:///a%20b/x%3Fy.go", false},
	} {
		if got, err := fileURI(tc.path, tc.windows); err != nil || got != tc.uri {
			t.Fatalf("%s: URI = %s (%v), want %s", tc.path, got, err, tc.uri)
		}
	}
	if _, err := fileURI("//?/C:/x", true); err == nil {
		t.Fatal("accepted a device path")
	}
	if _, err := FileURI("relative/file.go"); err == nil {
		t.Fatal("accepted a relative path")
	}
}
