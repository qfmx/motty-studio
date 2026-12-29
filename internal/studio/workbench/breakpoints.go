package workbench

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"motty/internal/studio/dap"
	"motty/internal/studio/delve"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
)

// BreakpointStore lives on the window thread, across editor and debugger
// replacements. Files and their point slices are immutable once published.
type BreakpointStore struct {
	files         map[string]breakpointFile
	nextID, count int
	revision      uint64
	// Preserve each dirty file’s disk projection independently.
	saved map[string]*breakpointFile
}

type breakpointFile struct {
	path     string
	stamp    document.Stamp
	revision uint64
	points   []point
	stale    bool
}

type point struct {
	id       int
	spec     dap.SourceBreakpoint
	disabled bool
}

func sourceKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	return path
}

func (s *BreakpointStore) put(f breakpointFile) {
	key := sourceKey(f.path)
	s.count += len(f.points) - len(s.files[key].points)
	s.revision++
	f.revision = s.revision
	if len(f.points) == 0 {
		delete(s.files, key)
		return
	}
	if s.files == nil {
		s.files = make(map[string]breakpointFile)
	}
	s.files[key] = f
}

func (s *BreakpointStore) discard(path string) {
	key := sourceKey(path)
	if saved := s.saved[key]; saved != nil {
		s.put(*saved)
		delete(s.saved, key)
	}
	if path == "" {
		s.put(breakpointFile{})
	}
}

func (w *Workbench) activateBreakpoints() {
	key := sourceKey(w.doc.Path())
	if f, ok := w.points.files[key]; ok && !f.stamp.Matches(w.doc.DiskStamp()) {
		f.stale = true
		w.points.put(f)
	}
	w.projectBreakpoints()
}

func (w *Workbench) savedBreakpoints(e *openDocument, old string, frozen breakpointFile) {
	s := &w.points
	path := e.doc.Path()
	key := sourceKey(path)
	if old != "" && !sameFilePath(old, path) {
		s.discard(old)
		if w.openDocument == e {
			w.activateBreakpoints()
		}
		return
	}
	live := s.files[sourceKey(old)]
	if old == "" {
		if e == w.openDocument {
			s.put(breakpointFile{})
		} else {
			live = e.untitledPoints
		}
		e.untitledPoints = breakpointFile{}
	}
	previous := s.saved[key]
	delete(s.saved, key)
	live.path, live.stamp = path, e.doc.DiskStamp()
	s.put(live)
	if e.doc.Dirty() {
		frozen.path, frozen.stamp = path, e.doc.DiskStamp()
		s.remember(key, frozen)
	}
	if e == w.openDocument {
		w.projectBreakpoints()
	}
	if previous != nil && len(previous.points) > 0 || len(live.points) > 0 || len(frozen.points) > 0 {
		w.persistBreakpoints()
	}
}

func (s *BreakpointStore) remember(key string, f breakpointFile) {
	if s.saved == nil {
		s.saved = make(map[string]*breakpointFile)
	}
	s.saved[key] = &f
}

// Returning to the save point also restores markers on deleted lines.
func (w *Workbench) trackBreakpointEdits() {
	s := &w.points
	key := sourceKey(w.doc.Path())
	if !w.doc.Dirty() {
		if s.saved[key] != nil {
			s.discard(w.doc.Path())
			w.projectBreakpoints()
		}
		return
	}
	f := s.files[key]
	if key != "" && s.saved[key] == nil {
		f.path = w.doc.Path()
		s.remember(key, f)
	}
	if len(f.points) != 0 {
		w.captureBreakpoints(false)
	}
}

func (w *Workbench) captureBreakpoints(explicit bool) {
	s := &w.points
	path := w.doc.Path()
	saved := s.saved[sourceKey(path)]
	f := s.files[sourceKey(path)]
	if len(f.points) == 0 {
		f.path = path
		f.stamp = w.doc.DiskStamp()
	}
	markers := w.doc.Breakpoints()
	total := s.count - len(f.points) + len(markers)
	if saved != nil && len(saved.points) > len(markers) {
		total += len(saved.points) - len(markers)
	}
	if total > dap.MaxBreakpoints {
		w.files.status = fmt.Sprintf("Limit: %d workspace breakpoints", dap.MaxBreakpoints)
		w.projectBreakpoints()
		return
	}
	byID := make(map[int]point, len(f.points))
	for _, p := range f.points {
		byID[p.id] = p
	}
	f.points = make([]point, 0, len(markers))
	for _, m := range markers {
		p, ok := byID[m.ID]
		if !ok {
			s.nextID++
			p.id = s.nextID
		}
		p.spec.Line = m.Line
		f.points = append(f.points, p)
	}
	s.put(f)
	if explicit {
		// Removing a marker is a user action, not a transient deletion caused by
		// editing text. Apply that removal to the saved position by stable ID.
		if saved != nil {
			for _, m := range markers {
				delete(byID, m.ID)
			}
			for id := range byID {
				saved.points = changedPoints(saved.points, id, "Remove", 0)
			}
		}
		w.persistBreakpoints()
	}
	w.breakpointsChanged()
}

func (w *Workbench) breakpointsChanged() {
	d := &w.debug
	if d.cancel != nil && !d.stopping {
		d.changed = true
		w.files.wake()
	}
	w.projectBreakpoints()
}

// Mutations use stable IDs, not the adapter's relocated line. An empty key
// can be a real (untitled) editor, so all-files scope is explicit.
func (w *Workbench) changePoints(key string, all bool, id int, action string, line int) {
	for k, f := range w.points.files {
		if !all && k != key {
			continue
		}
		updated := changedPoints(f.points, id, action, line)
		if slices.Equal(updated, f.points) {
			continue
		}
		slices.SortFunc(updated, func(a, b point) int { return cmp.Compare(a.spec.Line, b.spec.Line) })
		f.points = updated
		w.points.put(f)
	}
	for k, saved := range w.points.saved {
		if action != "Move" && (all || key == k) {
			saved.points = changedPoints(saved.points, id, action, line)
		}
	}
	w.persistBreakpoints()
	w.breakpointsChanged()
}

func changedPoints(points []point, id int, action string, line int) []point {
	updated := make([]point, 0, len(points))
	for _, p := range points {
		if id == 0 || id == p.id {
			switch action {
			case "Remove":
				continue
			case "Disable":
				p.disabled = true
			case "Enable":
				p.disabled = false
			case "Move":
				p.spec.Line = line
			}
		}
		updated = append(updated, p)
	}
	return updated
}

func (w *Workbench) reviewFile(key string) {
	f := w.points.files[key]
	if key != sourceKey(w.doc.Path()) || w.doc.Dirty() || !f.stale {
		return
	}
	f.stamp = w.doc.DiskStamp()
	if len(f.points) > 0 && f.points[len(f.points)-1].spec.Line > f.stamp.Lines() {
		w.files.status = "Move or remove out-of-range breakpoints first."
		return
	}
	f.stale = false
	w.points.put(f)
	w.persistBreakpoints()
	w.breakpointsChanged()
}

func (f breakpointFile) enabledCount() int {
	n := 0
	for _, p := range f.points {
		if !p.disabled {
			n++
		}
	}
	return n
}

func (f breakpointFile) source() delve.Source {
	src := delve.Source{Stamp: f.stamp, SourceBreakpoints: dap.SourceBreakpoints{Path: f.path}}
	if f.stale {
		src.Stamp = document.Stamp{}
	}
	for _, p := range f.points {
		if !p.disabled {
			src.Points = append(src.Points, p.spec)
		}
	}
	return src
}

func (w *Workbench) launchSources(d *debugState) []delve.Source {
	var sources []delve.Source
	for _, key := range slices.Sorted(maps.Keys(w.points.files)) {
		f := w.points.files[key]
		if d.skipped[f.path] != "" {
			continue
		}
		src := f.source()
		if len(src.Points) == 0 {
			continue
		}
		sources = append(sources, src)
		d.sent[key] = f
		d.opened[key] = f.stamp
	}
	return sources
}

// Only one setBreakpoints can be in flight. Recompute the delta after every
// acknowledgement, shrinking sets first to respect the global DAP limit.
func (w *Workbench) syncBreakpoints() {
	d := &w.debug
	d.changed = false
	var next delve.Source
	var nextKey string
	best := dap.MaxBreakpoints + 1
	choose := func(key string, f breakpointFile, delta int) {
		if delta < best || delta == best && key < nextKey {
			nextKey, next, best = key, f.source(), delta
		}
	}
	for key, old := range d.sent {
		if _, ok := w.points.files[key]; !ok {
			choose(key, breakpointFile{path: old.path}, -len(old.points))
		}
	}
	// Capabilities may change even while a set is in flight. Compare with
	// what was actually negotiated, not just the last observed event.
	renegotiate := map[string]bool{}
	for _, bp := range d.state.Breakpoints {
		if bp.RequestedLine == 0 {
			continue
		}
		key := sourceKey(bp.RequestedPath)
		f := d.sent[key]
		i, ok := slices.BinarySearchFunc(f.points, bp.RequestedLine, func(p point, line int) int { return cmp.Compare(p.spec.Line, line) })
		if ok && bp.Unsupported != (f.points[i].spec.Unsupported(d.state.Capabilities) != "") {
			renegotiate[key] = true
		}
	}
	for key, f := range w.points.files {
		old := d.sent[key]
		if f.revision == old.revision && !renegotiate[key] || d.skipped[f.path] != "" {
			continue
		}
		delta := f.enabledCount() - old.enabledCount()
		if delta == 0 && len(old.points) == 0 {
			continue
		}
		choose(key, f, delta)
	}
	if next.Path != "" {
		// sent tracks the in-flight definition. A reopened editor must never
		// display the previous verified location while its replacement is pending.
		for _, p := range d.sent[nextKey].points {
			delete(d.bindings, p.id)
		}
		if len(next.Points) == 0 {
			delete(d.sent, nextKey)
		} else {
			d.sent[nextKey] = w.points.files[nextKey]
			d.opened[nextKey] = next.Stamp
		}
		session, config := d.session, d.config
		startWindowJob(&d.update, w.files.wake, func(ctx context.Context) error {
			if err := config.CheckSource(next); err != nil {
				return fmt.Errorf("%s: %w", next.Path, err)
			}
			return session.SetBreakpoints(ctx, next.SourceBreakpoints)
		})
		return
	}
	// Publish only after all newer revisions have been sent. Never bind an
	// adapter-created breakpoint, or paint a different source on the same line.
	d.bindings = make(map[int]dap.Breakpoint)
	for _, bp := range d.state.Breakpoints {
		if bp.RequestedLine == 0 {
			continue
		}
		f := d.sent[sourceKey(bp.RequestedPath)]
		i, found := slices.BinarySearchFunc(f.points, bp.RequestedLine, func(p point, line int) int { return cmp.Compare(p.spec.Line, line) })
		if !found || f.points[i].disabled {
			continue
		}
		if !sameFilePath(filepath.Clean(bp.Path), f.path) || bp.Line < 1 || bp.Line > f.stamp.Lines() {
			bp.Verified = false
			bp.Message = "Adapter reported a different source or invalid line"
		}
		d.bindings[f.points[i].id] = bp
	}
	w.projectBreakpoints()
}

func (w *Workbench) marker(f breakpointFile, p point) (editor.Breakpoint, string) {
	m := editor.Breakpoint{ID: p.id, Line: p.spec.Line}
	d := &w.debug
	switch {
	case p.disabled:
		m.State = editor.BreakpointDisabled
		return m, "○ Disabled"
	case f.stale:
		m.State = editor.BreakpointRejected
		return m, "? Review source"
	case d.skipped[f.path] != "" && d.cancel != nil:
		m.State = editor.BreakpointRejected
		return m, "– Skipped: " + d.skipped[f.path]
	case d.cancel == nil || d.stopping || d.sent[sourceKey(f.path)].revision != f.revision:
		return m, "… Pending"
	}
	bp, ok := d.bindings[p.id]
	if !ok {
		return m, "… Pending"
	}
	if !bp.Verified {
		m.State = editor.BreakpointRejected
		return m, "! Rejected: " + bp.Message
	}
	m.State = editor.BreakpointVerified
	if bp.Line != m.Line {
		m.BoundLine = bp.Line
		return m, fmt.Sprintf("● Verified → %d", bp.Line)
	}
	return m, "● Verified"
}

func (w *Workbench) projectBreakpoints() {
	f := w.points.files[sourceKey(w.doc.Path())]
	markers := make([]editor.Breakpoint, 0, len(f.points))
	for _, p := range f.points {
		m, _ := w.marker(f, p)
		markers = append(markers, m)
	}
	w.doc.ProjectBreakpoints(markers)
}

func (w *Workbench) applyBreakpoint(key string, id int, spec dap.SourceBreakpoint) {
	s := &w.points
	f := s.files[key]
	if slices.ContainsFunc(f.points, func(p point) bool { return p.spec.Line == spec.Line && p.id != id }) {
		return
	}
	f.points = slices.Clone(f.points)
	if id == 0 {
		if key != sourceKey(w.doc.Path()) || s.count >= dap.MaxBreakpoints {
			return
		}
		if len(f.points) == 0 {
			f.path, f.stamp = w.doc.Path(), w.doc.DiskStamp()
		}
		s.nextID++
		f.points = append(f.points, point{id: s.nextID, spec: spec})
	} else {
		i := slices.IndexFunc(f.points, func(p point) bool { return p.id == id })
		if i < 0 || f.points[i].spec == spec {
			return
		}
		f.points[i].spec = spec
		// The condition is an explicit edit, unlike a draft's temporary line.
		if saved := s.saved[key]; saved != nil {
			saved.points = slices.Clone(saved.points)
			for i, p := range saved.points {
				if p.id == id {
					saved.points[i].spec.Condition = spec.Condition
					saved.points[i].spec.LogMessage = spec.LogMessage
				}
			}
		}
	}
	slices.SortFunc(f.points, func(a, b point) int { return cmp.Compare(a.spec.Line, b.spec.Line) })
	s.put(f)
	w.persistBreakpoints()
	w.breakpointsChanged()
}
