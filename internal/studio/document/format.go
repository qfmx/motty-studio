// Package document reads and writes local Studio documents without depending on Viva.
package document

import (
	"errors"
	"fmt"
	"strings"

	"motty/internal/filecontent"
)

const (
	// Leave editing headroom above the 10 MiB benchmark. The LSP frame
	// budget still has to accommodate a worst-case JSON-escaped snapshot.
	MaxBytes         = 12 << 20
	MaxAnalysisBytes = 4 << 20
)

const (
	LF byte = iota
	CRLF
	CR
)

// Format describes the original UTF-8 BOM and the default for new line breaks.
// Existing breaks are tracked separately, in the editing model.
type Format struct {
	BOM           bool
	DefaultEnding byte
}

func endingLabel(ending string) byte {
	switch ending {
	case "\r\n":
		return CRLF
	case "\r":
		return CR
	default:
		return LF
	}
}

var endings = [...]string{"\n", "\r\n", "\r"}

func decode(data []byte) (string, Format, []byte, error) {
	decoded, err := filecontent.Decode(data, "UTF-8", MaxBytes)
	if err != nil {
		return "", Format{}, nil, fmt.Errorf("open as UTF-8 text: %w", err)
	}
	labels := make([]byte, len(decoded.Format.Breaks))
	for i, ending := range decoded.Format.Breaks {
		labels[i] = endingLabel(ending)
	}
	return decoded.Value, Format{decoded.Format.BOM, endingLabel(decoded.Format.LineEnding)}, labels, nil
}

// Encode converts the editor's logical LF text and matching line-ending labels
// back to bytes. It refuses a mismatched snapshot instead of changing line endings.
func (f Format) Encode(value string, labels []byte) ([]byte, error) {
	if len(value) > MaxBytes {
		return nil, filecontent.ErrTooLarge
	}
	if strings.ContainsRune(value, '\r') || len(labels) != strings.Count(value, "\n") || int(f.DefaultEnding) >= len(endings) {
		return nil, errors.New("inconsistent document line endings")
	}
	breaks := make([]string, len(labels))
	for i, label := range labels {
		if int(label) >= len(endings) {
			return nil, errors.New("unknown document line ending")
		}
		breaks[i] = endings[label]
	}
	return filecontent.Encode(value, filecontent.Format{
		Encoding: "UTF-8", BOM: f.BOM, LineEnding: endings[f.DefaultEnding], Breaks: breaks,
	}, MaxBytes)
}
