package stdioframe

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestFrameReadsFragmentsAndConcatenatedMessages(t *testing.T) {
	first := `{"message":"你好🙂"}`
	second := `{"message":"next"}`
	var wire bytes.Buffer
	w := bufio.NewWriter(&wire)
	for _, body := range []string{first, second} {
		if err := Write(w, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	r := bufio.NewReaderSize(&chunkReader{r: &wire, n: 1}, MaxHeader)
	for _, want := range []string{first, second} {
		body, err := Read(r)
		if err != nil || string(body) != want {
			t.Fatalf("frame = %q, %v, want %q", body, err, want)
		}
	}
	if _, err := Read(r); !errors.Is(err, io.EOF) {
		t.Fatalf("clean EOF = %v", err)
	}
}

func TestFrameRejectsMalformedOrOversizedInput(t *testing.T) {
	for _, data := range []string{
		"X-Header: yes\r\n\r\n{}", "Content-Length: 2\r\ncontent-length: 2\r\n\r\n{}",
		"Content-Length: -1\r\n\r\n", "Content-Length: 0\r\n\r\n", "Content-Length: 9999999999\r\n\r\n",
		"Content-Length: 2\n\n{}", "Content-Length: 2\r\n\r\n{", "Content-Length: 1\r\n\r\n\xff",
		"Content-Length: 2\r\n" + strings.Repeat("x", MaxHeader) + "\r\n\r\n{}",
	} {
		if _, err := Read(bufio.NewReaderSize(strings.NewReader(data), MaxHeader)); err == nil {
			t.Fatalf("accepted malformed header/body of %d bytes: %.80q", len(data), data)
		}
	}
}

type chunkReader struct {
	r io.Reader
	n int
}

func (r *chunkReader) Read(p []byte) (int, error) { return r.r.Read(p[:min(len(p), r.n)]) }
