package workbench

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"motty/internal/studio/dap"
	"motty/internal/studio/document"
	"motty/internal/studio/settings"
)

// The disk format is deliberately independent of the DAP snapshot. In
// particular, a verified or relocated breakpoint never survives a session.
type breakpointProfile struct {
	Version      int                `json:"version"`
	Points       []storedBreakpoint `json:"breakpoints"`
	Fingerprints map[string]string  `json:"fingerprints,omitempty"`
}

type storedBreakpoint struct {
	ID         string `json:"id"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	Enabled    *bool  `json:"enabled"`
	Kind       string `json:"kind"`
	Condition  string `json:"condition,omitempty"`
	LogMessage string `json:"logMessage,omitempty"`
}

func (p storedBreakpoint) number() int {
	n, err := strconv.ParseInt(strings.TrimPrefix(p.ID, "bp-"), 10, 31)
	if err != nil || n < 1 || "bp-"+strconv.Itoa(int(n)) != p.ID {
		return 0
	}
	return int(n)
}

func validRelativeSource(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, "\\:\x00") && filepath.IsLocal(filepath.FromSlash(name))
}

func (v breakpointProfile) Validate() error {
	if v.Version != 1 || v.Points == nil || len(v.Points) > dap.MaxBreakpoints {
		return errors.New("invalid breakpoint list or unsupported version")
	}
	ids := make(map[int]bool)
	names := make(map[string]string)
	type location struct {
		path string
		line int
	}
	lines := make(map[location]bool)
	for _, p := range v.Points {
		id, key := p.number(), sourceKey(p.Path)
		position := location{key, p.Line}
		if id == 0 || ids[id] || !validRelativeSource(p.Path) || p.Line < 1 || p.Line > document.MaxBytes+1 || lines[position] || p.Enabled == nil || names[key] != "" && names[key] != p.Path {
			return errors.New("invalid or duplicate breakpoint")
		}
		if p.Kind != "stop" && p.Kind != "log" || p.Kind == "stop" && p.LogMessage != "" || p.Kind == "log" && strings.TrimSpace(p.LogMessage) == "" {
			return errors.New("invalid breakpoint kind or template")
		}
		ids[id], lines[position], names[key] = true, true, p.Path
	}
	for name, digest := range v.Fingerprints {
		if !validRelativeSource(name) || names[sourceKey(name)] != name || len(digest) != sha256.Size*2 {
			return errors.New("invalid source fingerprint")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return errors.New("invalid source fingerprint")
		}
	}
	return nil
}

type breakpointScope struct {
	root        string
	packageOnly bool
}

func (s breakpointScope) path(profile string) string {
	mode := "tree"
	if s.packageOnly {
		mode = "package"
	}
	key := sha256.Sum256([]byte(mode + "\x00" + sourceKey(s.root)))
	return filepath.Join(profile, "workspaces", hex.EncodeToString(key[:]), "debug.json")
}

func (s breakpointScope) contains(rel string) bool {
	return validRelativeSource(rel) && (!s.packageOnly || !strings.Contains(rel, "/"))
}

// The saved projection, not the dirty buffer, is the only safe position to
// restore after a crash or Discard. A draft may have removed every point.
func (s *BreakpointStore) snapshot(scope breakpointScope) breakpointProfile {
	v := breakpointProfile{Version: 1, Points: []storedBreakpoint{}, Fingerprints: make(map[string]string)}
	files := s.files
	if s.saved != nil && s.saved.path != "" {
		files = maps.Clone(files)
		if files == nil {
			files = make(map[string]breakpointFile)
		}
		files[sourceKey(s.saved.path)] = *s.saved
	}
	for _, key := range slices.Sorted(maps.Keys(files)) {
		f := files[key]
		if f.path == "" || len(f.points) == 0 {
			continue
		}
		name, err := filepath.Rel(scope.root, f.path)
		name = filepath.ToSlash(name)
		if err != nil || !scope.contains(name) {
			continue
		}
		if digest := f.stamp.Fingerprint(); !f.stale && digest != "" {
			v.Fingerprints[name] = digest
		}
		for _, p := range f.points {
			kind := "stop"
			if p.spec.LogMessage != "" {
				kind = "log"
			}
			enabled := !p.disabled
			v.Points = append(v.Points, storedBreakpoint{
				ID: "bp-" + strconv.Itoa(p.id), Path: name, Line: p.spec.Line, Kind: kind,
				Enabled: &enabled, Condition: p.spec.Condition, LogMessage: p.spec.LogMessage,
			})
		}
	}
	return v
}

// Do not follow links from a remembered path, even when a former directory
// is now a link. os.Root also confines the actual read against a concurrent swap.
func restoredStamp(root *os.Root, name string, remaining *int64) (document.Stamp, error) {
	var missing document.Stamp
	path := ""
	for part := range strings.SplitSeq(name, "/") {
		path = filepath.Join(path, part)
		info, err := root.Lstat(path)
		if err != nil {
			return missing, nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return missing, errors.New("linked breakpoint source; original file preserved")
		}
		if info.Mode().IsRegular() {
			if info.Size() > *remaining {
				return missing, nil
			}
			*remaining -= info.Size()
		}
	}
	stamp, _ := document.ReadStamp(root, path)
	return stamp, nil
}

func (v breakpointProfile) restore(scope breakpointScope) (BreakpointStore, error) {
	var store BreakpointStore
	if len(v.Points) == 0 {
		return store, nil
	}
	root, err := os.OpenRoot(scope.root)
	if err != nil {
		return store, err
	}
	defer root.Close()
	// Never scan a workspace. Inspect only the listed sources, with a bounded
	// aggregate read budget; the remainder must be reviewed before sending.
	remaining := int64(64 << 20)
	for _, p := range v.Points {
		if !scope.contains(p.Path) {
			return BreakpointStore{}, errors.New("breakpoint outside selected scope")
		}
		path := filepath.Join(scope.root, filepath.FromSlash(p.Path))
		f, exists := store.files[sourceKey(path)]
		if !exists {
			stamp, err := restoredStamp(root, p.Path, &remaining)
			if err != nil {
				return BreakpointStore{}, err
			}
			digest := v.Fingerprints[p.Path]
			f = breakpointFile{path: path, stamp: stamp, stale: digest == "" || !strings.EqualFold(digest, stamp.Fingerprint())}
		}
		if p.Line > f.stamp.Lines() {
			f.stale = true
		}
		id := p.number()
		store.nextID = max(store.nextID, id)
		f.points = append(f.points, point{id: id, disabled: !*p.Enabled, spec: dap.SourceBreakpoint{Line: p.Line, Condition: p.Condition, LogMessage: p.LogMessage}})
		store.put(f)
	}
	for _, f := range store.files {
		slices.SortFunc(f.points, func(a, b point) int { return cmp.Compare(a.spec.Line, b.spec.Line) })
	}
	return store, nil
}

type breakpointStorage struct {
	scope     breakpointScope
	file      *settings.File[breakpointProfile]
	blocked   error
	changed   bool
	hasPoints bool
}

func openBreakpointStorage(profile string, scope breakpointScope, wake func()) (breakpointStorage, BreakpointStore) {
	if profile == "" || scope.root == "" {
		return breakpointStorage{}, BreakpointStore{}
	}
	d := breakpointStorage{scope: scope}
	path := scope.path(profile)
	for _, dir := range []string{filepath.Join(profile, "workspaces"), filepath.Dir(path)} {
		if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
			d.blocked = errors.New("invalid breakpoint storage directory")
			return d, BreakpointStore{}
		}
	}
	empty := breakpointProfile{Version: 1, Points: []storedBreakpoint{}}
	file, v := settings.OpenDebounced(path, empty, wake, 300*time.Millisecond)
	d.file = file
	d.hasPoints = len(v.Points) > 0
	if err := file.Err(); err != nil {
		d.blocked = err
		return d, BreakpointStore{}
	}
	store, err := v.restore(scope)
	if err != nil {
		file.Close()
		d.blocked = fmt.Errorf("debug.json preserved; changes are temporary: %w", err)
	}
	return d, store
}

func (d *breakpointStorage) err() error {
	if d.blocked != nil {
		return d.blocked
	}
	return d.file.Err()
}

func (w *Workbench) persistBreakpoints() {
	d := &w.bpDisk
	if d.scope.root == "" {
		return
	}
	snapshot := w.points.snapshot(d.scope)
	if !d.hasPoints && len(snapshot.Points) == 0 && !d.changed {
		return
	}
	d.changed = true
	if d.blocked == nil {
		d.file.Save(snapshot)
	}
}

// Command-line Delve is configured before the native window opens. Loading
// definitions does not launch Delve, restore trust or open a document.
func (w *Workbench) loadDebugBreakpoints() {
	c := w.debug.config
	if c == nil || w.prefs.profile == "" {
		return
	}
	scope := breakpointScope{root: c.Root}
	if c.Root == "" {
		scope = breakpointScope{root: c.Dir, packageOnly: true}
	}
	w.bpDisk.file.Close()
	w.bpDisk, w.points = openBreakpointStorage(w.prefs.profile, scope, w.files.wake)
	w.activateBreakpoints()
}

// Run the barrier before detaching any tools or replacing the editor. If a
// write failed, the old workspace is still usable and the user can retry.
func (w *Workbench) flushBreakpointChanges(leave func()) {
	d := &w.bpDisk
	if !d.changed {
		leave()
		return
	}
	file, blocked := d.file, d.blocked
	w.runFile("Saving breakpoints", func() fileResult {
		err := blocked
		if err == nil {
			err = file.Flush()
		}
		return fileResult{after: func() {
			if err != nil {
				w.bpView.saveFailed, w.bpView.afterFailure = true, leave
				w.files.status = "Breakpoints not saved"
				return
			}
			d.changed = false
			leave()
		}}
	})
}
