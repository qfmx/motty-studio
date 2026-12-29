package lsp

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

type Encoding string

const (
	UTF8  Encoding = "utf-8"
	UTF16 Encoding = "utf-16"
)

type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

var errPosition = errors.New("invalid LSP source position")

// PositionAt converts a UTF-8 byte boundary to a zero-based LSP position. It
// rejects offsets inside a rune or a CRLF separator instead of rounding them.
func PositionAt(value string, offset int, enc Encoding) (Position, error) {
	if !boundary(value, offset) || (enc != UTF8 && enc != UTF16) {
		return Position{}, errPosition
	}
	var pos Position
	for i := 0; i < offset; {
		next := nextLine(value, i)
		if next != i {
			pos.Line++
			pos.Character = 0
			i = next
		} else {
			r, size := utf8.DecodeRuneInString(value[i:offset])
			pos.Character += units(enc, r, size)
			i += size
		}
	}
	return pos, nil
}

// OffsetAt converts a zero-based LSP position to a UTF-8 byte boundary. A
// character beyond the line end is clamped there as specified by LSP.
func OffsetAt(value string, pos Position, enc Encoding) (int, error) {
	if pos.Line < 0 || pos.Character < 0 || (enc != UTF8 && enc != UTF16) {
		return 0, errPosition
	}
	i := 0
	for line := 0; line < pos.Line; line++ {
		n := strings.IndexAny(value[i:], "\r\n")
		if n == -1 {
			return 0, errPosition
		}
		i = nextLine(value, i+n)
	}
	return lineOffset(value, i, pos.Character, enc)
}

func lineOffset(value string, i, character int, enc Encoding) (int, error) {
	for col := 0; col < character && i < len(value) && nextLine(value, i) == i; {
		r, size := utf8.DecodeRuneInString(value[i:])
		col += units(enc, r, size)
		if col > character {
			return 0, errPosition
		}
		i += size
	}
	return i, nil
}

// LineMap indexes a source snapshot once for batches of LSP ranges.
type LineMap struct {
	value  string
	starts []int
}

func NewLineMap(value string) LineMap {
	m := LineMap{value: value, starts: []int{0}}
	for i := 0; i < len(value); {
		n := strings.IndexAny(value[i:], "\r\n")
		if n < 0 {
			break
		}
		i = nextLine(value, i+n)
		m.starts = append(m.starts, i)
	}
	return m
}

func (m LineMap) OffsetAt(pos Position, enc Encoding) (int, error) {
	if pos.Line < 0 || pos.Line >= len(m.starts) || pos.Character < 0 || (enc != UTF8 && enc != UTF16) {
		return 0, errPosition
	}
	return lineOffset(m.value, m.starts[pos.Line], pos.Character, enc)
}

func nextLine(value string, i int) int {
	switch value[i] {
	case '\r':
		if i+1 < len(value) && value[i+1] == '\n' {
			return i + 2
		}
		return i + 1
	case '\n':
		return i + 1
	}
	return i
}

func units(enc Encoding, r rune, size int) int {
	if enc == UTF8 {
		return size
	}
	if r > 0xffff {
		return 2
	}
	return 1
}

func boundary(value string, i int) bool {
	return i >= 0 && i <= len(value) && (i == len(value) || utf8.RuneStart(value[i])) &&
		!(i > 0 && i < len(value) && value[i-1] == '\r' && value[i] == '\n')
}

type contentChange struct {
	Range *Range `json:"range,omitempty"`
	Text  string `json:"text"`
}

// incrementalChange computes one replacement between two committed snapshots.
// Coalesced edits do not require preserving the editor's intermediate states.
func incrementalChange(before, after string, enc Encoding) contentChange {
	start := 0
	for start < min(len(before), len(after)) && before[start] == after[start] {
		start++
	}
	for !boundary(before, start) || !boundary(after, start) {
		start--
	}
	a, b := len(before), len(after)
	for a > start && b > start && before[a-1] == after[b-1] {
		a--
		b--
	}
	for !boundary(before, a) || !boundary(after, b) {
		a++
		b++
	}
	from, _ := PositionAt(before, start, enc)
	to, _ := PositionAt(before, a, enc)
	return contentChange{Range: &Range{Start: from, End: to}, Text: after[start:b]}
}

// FileURI escapes an absolute native path for LSP, including Windows drives
// and UNC shares. Relative paths and Windows device paths are not documents.
func FileURI(path string) (string, error) {
	if !filepath.IsAbs(path) || !utf8.ValidString(path) {
		return "", errors.New("LSP requires an absolute UTF-8 path")
	}
	return fileURI(filepath.ToSlash(filepath.Clean(path)), runtime.GOOS == "windows")
}

func fileURI(path string, windows bool) (string, error) {
	u := url.URL{Scheme: "file", Path: path}
	if windows {
		switch {
		case strings.HasPrefix(path, "//?/") || strings.HasPrefix(path, "//./"):
			return "", errors.New("unsupported Windows device path for LSP")
		case strings.HasPrefix(path, "//"):
			host, share, ok := strings.Cut(path[2:], "/")
			if !ok || host == "" || share == "" {
				return "", errors.New("LSP UNC path must name a share")
			}
			u.Host, u.Path = host, "/"+share
		case len(path) >= 3 && path[1] == ':' && path[2] == '/':
			u.Path = "/" + strings.ToUpper(path[:1]) + path[1:]
		default:
			return "", fmt.Errorf("LSP Windows path must name a drive or share")
		}
	}
	return u.String(), nil
}

// FilePath accepts only absolute file URIs, not arbitrary URLs or device paths.
func FilePath(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(uri, "#") || !strings.HasPrefix(u.Path, "/") || strings.ContainsRune(u.Path, 0) ||
		!utf8.ValidString(u.Path) {
		return "", errors.New("invalid local file URI")
	}
	path := u.Path
	if runtime.GOOS == "windows" {
		if strings.ContainsRune(path, '\\') {
			return "", errors.New("Windows file URI must use forward slashes")
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			if strings.ContainsAny(u.Host, `:\/?`) {
				return "", errors.New("invalid UNC host")
			}
			if strings.ContainsRune(path, ':') {
				return "", errors.New("invalid UNC path")
			}
			path = "//" + u.Host + path
		} else if strings.HasPrefix(path, "//") {
			return "", errors.New("UNC file URI must name a host")
		} else {
			path = strings.TrimPrefix(path, "/")
			if len(path) < 3 || path[1] != ':' || strings.ContainsRune(path[2:], ':') {
				return "", errors.New("invalid Windows drive path")
			}
		}
	} else if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", errors.New("remote file URI not supported")
	}
	path = filepath.Clean(filepath.FromSlash(path))
	if _, err := FileURI(path); err != nil {
		return "", err
	}
	return path, nil
}

// Input paths are already canonical. Normalize server file URIs through
// FilePath first, so escaping, localhost and drive spelling do not split a URI.
func pathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	return path
}
