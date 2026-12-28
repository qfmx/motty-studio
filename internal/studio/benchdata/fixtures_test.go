package benchdata

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFixtureShapes(t *testing.T) {
	for _, tc := range []struct {
		kind         string
		bytes, lines int
		newlines     int
	}{
		{Small, 100 << 10, 2_561, 2_561},
		{Lines100K, len(header) + (100_000-1)*lineLen, 100_000, 100_000},
		{LongLine, 1 << 20, 1, 0},
		{Target, 10 << 20, 100_000, 100_000},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			f, err := Make(tc.kind)
			if err != nil || len(f.Source) != tc.bytes || !utf8.ValidString(f.Source) || !strings.Contains(f.Source, "中文🙂") {
				t.Fatalf("size=%d, valid UTF-8=%t, err=%v", len(f.Source), utf8.ValidString(f.Source), err)
			}
			breaks := strings.Count(f.Source, "\n")
			if tc.lines != 0 && (f.Lines != tc.lines || breaks != tc.newlines) {
				t.Fatalf("line count=%d, newlines=%d", f.Lines, breaks)
			}
		})
	}
	if fixture, _ := Make(Lines100K); !strings.Contains(fixture.Source, "var row000001") || !strings.Contains(fixture.Source, "var row099999") {
		t.Fatal("source rows are not individually numbered")
	}
	if source := Paste(); len(source) != 100<<10 || !strings.HasPrefix(source, "//") || !strings.HasSuffix(source, "\n") {
		t.Fatal("invalid paste fixture")
	}
}
