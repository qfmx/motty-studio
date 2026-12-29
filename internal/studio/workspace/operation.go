package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Paths are always relative to the inspected root, never the process cwd.
type Operation struct {
	Kind, From, To string
	Source         os.FileInfo
	Count          int
}

func validRelative(p string) bool {
	return p != "." && filepath.IsLocal(p) && filepath.Clean(p) == p && !strings.ContainsAny(p, ":\x00")
}

func (r Root) InspectSource(rel string, recursive bool) (os.FileInfo, int, error) {
	if !validRelative(rel) {
		return nil, 0, fs.ErrInvalid
	}
	pin, err := r.Pin(rel)
	if err != nil {
		return nil, 0, err
	}
	defer pin.Close()
	f, err := pin.Open(rel)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	count := 1
	if recursive && info.IsDir() {
		count = 0
		err = fs.WalkDir(pin.FS(), filepath.ToSlash(rel), func(_ string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !e.IsDir() && !e.Type().IsRegular() {
				return fs.ErrInvalid
			}
			count++
			return nil
		})
	}
	return info, count, err
}

func (r Root) Apply(op Operation) error {
	if op.Kind == "Move" || op.Kind == "Recycle" {
		i, n, err := r.InspectSource(op.From, op.Kind == "Recycle")
		if err != nil {
			return err
		}
		if op.Source == nil || !os.SameFile(i, op.Source) || n != op.Count {
			return errors.New("source changed; review again")
		}
		if op.Kind == "Recycle" {
			return recycle(filepath.Join(r.path, op.From))
		}
	}
	if !validRelative(op.To) {
		return fs.ErrInvalid
	}
	pin, err := r.Pin(filepath.Dir(op.To))
	if err != nil {
		return err
	}
	defer pin.Close()
	switch op.Kind {
	case "New file":
		f, err := pin.OpenFile(op.To, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
		if err != nil {
			return err
		}
		return f.Close()
	case "New folder":
		return pin.Mkdir(op.To, 0777)
	case "Move":
		if rel, err := filepath.Rel(op.From, op.To); err == nil && filepath.IsLocal(rel) && !(op.From != op.To && strings.EqualFold(op.From, op.To)) {
			return errors.New("cannot move into itself")
		}
		return moveExclusive(r.path, op.From, op.To)
	}
	return fs.ErrInvalid
}
