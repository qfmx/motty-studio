package document

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var (
	ErrConflict = errors.New("the file on disk has changed since it was opened or saved")
	ErrExists   = errors.New("the Save As destination already exists")
)

// Version is the disk baseline. It is immutable and may be sent to a worker.
type Version struct {
	path string
	info os.FileInfo
	data []byte
}

func (v Version) Path() string { return v.path }

type Opened struct {
	Version Version
	Value   string
	Format  Format
	Endings []byte
}

func Open(path string) (Opened, error) {
	canonical, err := canonicalPath(path)
	if err != nil {
		return Opened{}, err
	}
	v, err := readVersion(canonical)
	if err != nil {
		return Opened{}, err
	}
	value, format, labels, err := decode(v.data)
	if err != nil {
		return Opened{}, err
	}
	return Opened{v, value, format, labels}, nil
}

func canonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func readVersion(path string) (Version, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Version{}, err
	}
	if !info.Mode().IsRegular() {
		return Version{}, errors.New("Studio can only edit regular files")
	}
	if info.Size() > MaxBytes {
		return Version{}, fmt.Errorf("file exceeds the %d MiB editing limit", MaxBytes>>20)
	}
	file, err := os.Open(path)
	if err != nil {
		return Version{}, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return Version{}, err
	}
	if !sameVersion(info, before) {
		return Version{}, ErrConflict
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxBytes+1))
	if err != nil {
		return Version{}, err
	}
	if err := checkFileSize(data); err != nil {
		return Version{}, err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return Version{}, err
	}
	if !sameVersion(before, after) || int64(len(data)) != before.Size() {
		return Version{}, ErrConflict
	}
	return Version{path, after, data}, nil
}

// The decoder allocates a label per line and the editor lays out whole
// lines. Bound both extremes before decoding or publishing a large document.
func checkFileSize(data []byte) error {
	if len(data) <= MaxAnalysisBytes {
		return nil
	}
	if len(data) > MaxBytes {
		return fmt.Errorf("file exceeds the %d MiB editing limit", MaxBytes>>20)
	}
	for lines := 0; len(data) > 0; lines++ {
		if lines >= 200_000 {
			return errors.New("files over 4 MiB are limited to 200,000 lines")
		}
		end := bytes.IndexAny(data, "\r\n")
		if end < 0 {
			end = len(data)
		}
		if end > 1<<20 {
			return errors.New("files over 4 MiB are limited to 1 MiB per line")
		}
		if end == len(data) {
			break
		}
		if data[end] == '\r' && end+1 < len(data) && data[end+1] == '\n' {
			end++
		}
		data = data[end+1:]
	}
	return nil
}

func sameVersion(a, b os.FileInfo) bool {
	return b.Mode().IsRegular() && os.SameFile(a, b) && a.Mode() == b.Mode() &&
		a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// Check verifies that the disk file still matches this baseline.
func (v Version) Check() error {
	if v.info == nil {
		return ErrConflict
	}
	path, err := canonicalPath(v.path)
	if err != nil || path != v.path {
		return ErrConflict
	}
	current, err := readVersion(v.path)
	if err != nil || !sameVersion(v.info, current.info) || !bytes.Equal(v.data, current.data) {
		return ErrConflict
	}
	return nil
}
