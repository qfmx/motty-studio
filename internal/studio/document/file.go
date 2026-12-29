package document

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

var (
	ErrConflict = errors.New("the file on disk has changed since it was opened or saved")
	ErrExists   = errors.New("the Save As destination already exists")
)

// Version is the disk baseline. It is immutable and may be sent to a worker.
type Version struct {
	path  string
	info  os.FileInfo
	data  []byte
	stamp Stamp
}

// Stamp identifies a saved source without retaining the file contents for
// every closed editor that still has breakpoints. Computed on the file worker.
type Stamp struct {
	info   os.FileInfo
	digest [sha256.Size]byte
	lines  int
}

func newVersion(path string, info os.FileInfo, data []byte) Version {
	lines := 1 + bytes.Count(data, []byte("\n")) + bytes.Count(data, []byte("\r")) - bytes.Count(data, []byte("\r\n"))
	return Version{path, info, data, Stamp{info, sha256.Sum256(data), lines}}
}

func (v Version) Stamp() Stamp                 { return v.stamp }
func (s Stamp) Lines() int                     { return s.lines }
func (s Stamp) ModifiedAfter(t time.Time) bool { return s.info != nil && s.info.ModTime().After(t) }
func (s Stamp) Fingerprint() string {
	if s.info == nil {
		return ""
	}
	return hex.EncodeToString(s.digest[:])
}

// ReadStamp reads only within a pinned root, even if an intermediate directory
// is swapped for a link while restoring a workspace. Discard the bytes promptly.
func ReadStamp(root *os.Root, relative string) (Stamp, error) {
	v, err := readLocalVersion(relative, root.Lstat, root.Open)
	return v.stamp, err
}

func (s Stamp) Matches(other Stamp) bool {
	return s.info != nil && other.info != nil && sameVersion(s.info, other.info) && s.digest == other.digest
}

func (s Stamp) Check(path string) error {
	canonical, err := canonicalPath(path)
	if err != nil || canonical != path {
		return ErrConflict
	}
	v, err := readVersion(path)
	if err != nil || !s.Matches(v.stamp) {
		return ErrConflict
	}
	return nil
}

// Identity is resolved on a worker. Stat the open handle: on Windows a
// path-only FileInfo may lazily query a different file after replacement.
type Identity struct {
	Path string
	info os.FileInfo
}

func Identify(path string) (Identity, error) {
	path, err := canonicalPath(path)
	if err != nil {
		return Identity{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return Identity{}, err
	}
	if !info.Mode().IsRegular() {
		return Identity{}, errors.New("Studio can only edit regular files")
	}
	f, err := os.Open(path)
	if err != nil {
		return Identity{}, err
	}
	defer f.Close()
	info, err = f.Stat()
	return Identity{path, info}, err
}

func (v Version) Identity() Identity { return Identity{v.path, v.info} }
func (id Identity) Same(other Identity) bool {
	return id.Path != "" && (id.Path == other.Path || id.info != nil && other.info != nil && os.SameFile(id.info, other.info))
}

func (v Version) Path() string   { return v.path }
func (v Version) ReadOnly() bool { return v.info != nil && v.info.Mode().Perm()&0o222 == 0 }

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
	return decoded(v)
}

// OpenAt reads a project-tree file through the checked root, not through
// its display path. Keep an absolute baseline for subsequent saves.
func OpenAt(root *os.Root, relative string) (Opened, error) {
	v, err := readLocalVersion(relative, root.Lstat, root.Open)
	if err != nil {
		return Opened{}, err
	}
	v.path = filepath.Join(root.Name(), relative)
	return decoded(v)
}

func decoded(v Version) (Opened, error) {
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
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	return Destination(resolved)
}

func readVersion(path string) (Version, error) {
	return readLocalVersion(path, os.Lstat, os.Open)
}

func readLocalVersion(path string, lstat func(string) (os.FileInfo, error), open func(string) (*os.File, error)) (Version, error) {
	info, err := lstat(path)
	if err != nil {
		return Version{}, err
	}
	if !info.Mode().IsRegular() {
		return Version{}, errors.New("Studio can only edit regular files")
	}
	if info.Size() > MaxBytes {
		return Version{}, fmt.Errorf("file exceeds the %d MiB editing limit", MaxBytes>>20)
	}
	file, err := open(path)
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
	after, err := lstat(path)
	if err != nil {
		return Version{}, err
	}
	if !sameVersion(before, after) || int64(len(data)) != before.Size() {
		return Version{}, ErrConflict
	}
	return newVersion(path, before, data), nil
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

// Relocated preserves the original disk baseline, including its identity. A
// concurrent external edit must still be detected on the next save.
func (v Version) Relocated(path string) Version { v.path = path; return v }

// RecoveryKey is intentionally stricter than a content fingerprint. A draft
// must not bind to a different file merely because it has identical text.
func (s Stamp) RecoveryKey() string {
	if s.info == nil {
		return ""
	}
	return fmt.Sprintf("%s:%d:%s", s.Fingerprint(), s.info.ModTime().UnixNano(), fileIdentity(s.info))
}
