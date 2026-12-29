package document

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Save stages the complete replacement beside the original, then verifies the
// baseline immediately before renaming. A stale or missing target is never
// intentionally overwritten. The check and rename are separate OS operations.
func (v Version) Save(data []byte) (Version, error) {
	if v.info == nil {
		return Version{}, errors.New("document has no original file; use Save As")
	}
	if err := v.Check(); err != nil {
		return Version{}, err
	}
	if v.info.Mode().Perm()&0o222 == 0 {
		return Version{}, fs.ErrPermission
	}
	return writeVersion(v.path, data, v.info.Mode().Perm(), func(stage string) error {
		if err := v.Check(); err != nil {
			return err
		}
		return os.Rename(stage, v.path)
	})
}

// Destination resolves the parent of a not-yet-created file. Call on a
// worker before reserving the name, and again at exclusive publication.
func Destination(path string) (string, error) {
	if path == "" {
		return "", errors.New("empty Save As path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	dir, err := resolveDirectory(filepath.Dir(absolute))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(absolute)), nil
}

// SaveAs creates a new named document and never replaces an existing file, even
// if it appears after the native picker closed. Publish via an exclusive link
// to the completed file, not by opening the final destination for writing.
func SaveAs(path string, data []byte) (Version, error) {
	path, err := Destination(path)
	if err != nil {
		return Version{}, err
	}
	if _, err := os.Lstat(path); err == nil {
		return Version{}, ErrExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return Version{}, err
	}
	return writeVersion(path, data, 0o600, func(stage string) error {
		if err := publishNew(stage, path); errors.Is(err, os.ErrExist) {
			return ErrExists
		} else {
			return err
		}
	})
}

func writeVersion(path string, data []byte, mode fs.FileMode, publish func(string) error) (Version, error) {
	if err := checkFileSize(data); err != nil {
		return Version{}, err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".studio-save-*")
	if err != nil {
		return Version{}, err
	}
	stage := file.Name()
	defer os.Remove(stage)
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return Version{}, err
	}
	if err := file.Chmod(mode); err != nil {
		return Version{}, err
	}
	if err := file.Sync(); err != nil {
		return Version{}, err
	}
	// Read file identity from the still-open handle, not from the destination
	// after publishing: another process could already have replaced that name.
	info, err := file.Stat()
	if err != nil {
		return Version{}, err
	}
	if err := file.Close(); err != nil {
		return Version{}, err
	}
	if err := publish(stage); err != nil {
		return Version{}, err
	}
	return newVersion(path, info, bytes.Clone(data)), nil
}
