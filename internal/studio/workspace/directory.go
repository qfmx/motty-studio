package workspace

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Entry contains no document state. Links and special files are visible but
// never traversed or opened by the project tree.
type Entry struct {
	Name string
	Type fs.FileMode
}

// Pin verifies the project generation's root before each tree operation.
// A stale row is not authority to follow a directory replaced by a link.
// Callers use the returned handle for the actual listing or read and close it.
func (r Root) Pin(relative string) (*os.Root, error) {
	if !filepath.IsLocal(relative) || filepath.Clean(relative) != relative {
		return nil, fs.ErrInvalid
	}
	root, err := os.OpenRoot(r.path)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err == nil && !os.SameFile(r.info, info) {
		err = errors.New("project folder replaced; reopen the project")
	}
	if err == nil && relative != "." {
		var path string
		for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
			path = filepath.Join(path, part)
			info, err = root.Lstat(path)
			if err != nil {
				break
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				err = errors.New("links and special files are not followed by the project tree")
				break
			}
		}
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

// ReadDirectory reads exactly one level. Bound each OS call so cancellation
// does not have to wait for a large directory to be fully enumerated.
func (r Root) ReadDirectory(ctx context.Context, relative string) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := r.Pin(relative)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(relative)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var entries []Entry
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := dir.ReadDir(256)
		for _, entry := range batch {
			entries = append(entries, Entry{entry.Name(), entry.Type()})
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		if a.Type.IsDir() != b.Type.IsDir() {
			if a.Type.IsDir() {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}
