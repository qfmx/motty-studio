// Package stdioframe implements the Content-Length framing shared by protocol and DAP.
package stdioframe

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MaxHeader = 8 << 10
	MaxBody   = 32 << 20 // a 4 MiB document can expand in JSON
)

func Read(r *bufio.Reader) ([]byte, error) {
	length, used := 0, 0
	for {
		line, err := r.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && (used != 0 || len(line) != 0) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		used += len(line)
		if used > MaxHeader || len(line) < 2 || line[len(line)-2] != '\r' {
			return nil, errors.New("invalid protocol header")
		}
		if len(line) == 2 {
			break
		}
		key, value, ok := strings.Cut(string(line[:len(line)-2]), ":")
		if !ok || key == "" {
			return nil, errors.New("invalid protocol header field")
		}
		if strings.EqualFold(key, "Content-Length") {
			n, err := strconv.ParseUint(strings.Trim(value, " \t"), 10, 32)
			if length != 0 || err != nil || n == 0 || n > MaxBody {
				return nil, errors.New("invalid protocol Content-Length")
			}
			length = int(n)
		}
	}
	if length == 0 {
		return nil, errors.New("missing protocol Content-Length")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	if !utf8.Valid(body) {
		return nil, errors.New("protocol body is not UTF-8")
	}
	return body, nil
}

func Write(w *bufio.Writer, body []byte) error {
	if len(body) == 0 || len(body) > MaxBody {
		return errors.New("protocol body is outside the size limit")
	}
	if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	if _, err := w.Write(body); err != nil {
		return err
	}
	return w.Flush()
}
