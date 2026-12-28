// Package benchdata produces deterministic UTF-8 fixtures for Studio benchmarks.
package benchdata

import (
	"fmt"
	"strings"
)

const (
	Small     = "100KiB"
	Lines100K = "100KLines"
	LongLine  = "LongLine"
	Target    = "10MiBTarget"
)

const (
	header  = "package fixture\n"
	prefix  = "var row"
	suffix  = " = \"中文🙂 e\u03010123456\""
	lineLen = len(prefix) + 6 + len(suffix) + 1 // 40 bytes per numbered declaration
)

// Fixture describes a generated source file. Lines counts physical source
// lines; a trailing newline may yield one extra empty editor row.
type Fixture struct {
	Source string
	Lines  int
}

func Make(kind string) (Fixture, error) {
	switch kind {
	case Small:
		return sizedSmall(header, prefix), nil
	case Lines100K:
		return numbered(header, prefix, 100_000-1, lineLen, 0, 0), nil
	case LongLine:
		return Fixture{"// 中文🙂 " + strings.Repeat("x", (1<<20)-len("// 中文🙂 ")), 1}, nil
	case Target:
		const size, count = 10 << 20, 100_000
		return numbered(header, prefix, count-1, (size-len(header))/(count-1), (size-len(header))%(count-1), 0), nil
	default:
		return Fixture{}, fmt.Errorf("unknown fixture %q: use %s, %s, %s or %s", kind, Small, Lines100K, LongLine, Target)
	}
}

func sizedSmall(head, start string) Fixture {
	const size = 100 << 10
	count := (size - len(head) - 3) / lineLen
	return numbered(head, start, count, lineLen, 0, size-len(head)-count*lineLen)
}

// Numbered rows have distinct text so a scroll has to repaint real source
// labels, not just the line numbers of identical repeated rows.
func numbered(head, start string, count, width, extra, tail int) Fixture {
	var out strings.Builder
	out.Grow(len(head) + count*width + extra + tail)
	out.WriteString(head)
	pad := strings.Repeat(" ", width-lineLen)
	var number [6]byte
	for line := 0; line < count; line++ {
		value := line + 1
		for i := len(number) - 1; i >= 0; i-- {
			number[i] = '0' + byte(value%10)
			value /= 10
		}
		out.WriteString(start)
		out.Write(number[:])
		out.WriteString(suffix)
		out.WriteString(pad)
		if line < extra {
			out.WriteByte(' ')
		}
		out.WriteByte('\n')
	}
	if tail > 0 {
		out.WriteString("//" + strings.Repeat("x", tail-3) + "\n")
		count++
	}
	return Fixture{out.String(), count + 1}
}

// Paste returns a 100 KiB multi-line Go comment fragment.
func Paste() string { return sizedSmall("// pasted block\n", "// row ").Source }
