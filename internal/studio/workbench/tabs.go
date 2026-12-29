package workbench

import (
	"path/filepath"
	"slices"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
)

// entries is the tab order. Navigation refers to live instance IDs, not
// positions. Closed tabs retain paths only, never an editor or a draft.
type tabStrip struct {
	titles   []tabTitle
	preview  int
	history  []int
	current  int
	closed   []string
	drag     ui.DragState
	hits     map[gfx.ID]int
	menu     bool
	seen     int
	viewport float32
}

func (t *tabStrip) visit(id int) {
	if len(t.history) > 0 {
		if t.history[t.current] == id {
			return
		}
		t.history = t.history[:t.current+1]
	}
	t.history = append(t.history, id)
	if len(t.history) > 128 {
		t.history = slices.Delete(t.history, 0, 1)
	}
	t.current = len(t.history) - 1
}

func (t *tabStrip) keep(e *openDocument) {
	if t.preview == e.docID {
		t.preview = 0
	}
}

func (t *tabStrip) forget(e *openDocument, remember bool) {
	t.keep(e)
	if path := e.doc.Path(); remember && path != "" {
		t.closed = slices.DeleteFunc(t.closed, func(old string) bool { return sameFilePath(old, path) })
		t.closed = append(t.closed, path)
		if len(t.closed) > 32 {
			t.closed = slices.Delete(t.closed, 0, 1)
		}
	}
	kept := t.history[:0]
	for i, id := range t.history {
		if id != e.docID && (len(kept) == 0 || kept[len(kept)-1] != id) {
			kept = append(kept, id)
		}
		if i == t.current {
			t.current = max(0, len(kept)-1)
		}
	}
	t.history = kept
}

func (w *Workbench) navigateTab(delta int) {
	t := w.tabs
	i := t.current + delta
	if i < 0 || i >= len(t.history) {
		return
	}
	for _, e := range w.entries {
		if e.docID == t.history[i] {
			w.cancelOpen()
			w.switchDebugSource(e.doc.Path(), e.doc.DiskStamp(), func() { t.current = i; w.activate(e) })
			return
		}
	}
}

func (w *Workbench) reopenTab() {
	t := w.tabs
	for len(t.closed) > 0 {
		last := len(t.closed) - 1
		path := t.closed[last]
		t.closed = slices.Delete(t.closed, last, last+1)
		if w.find(document.Identity{Path: path}) != nil {
			continue
		}
		if w.folder.current != nil {
			if rel, err := filepath.Rel(w.projectPath(), path); err == nil && filepath.IsLocal(rel) {
				w.openTreePath(rel, false)
				return
			}
		}
		w.OpenPath(path)
		return
	}
}

// Replace a preview only after the next file was successfully read and
// navigation accepted. Recheck at that instant: typing can outpace the read.
func (w *Workbench) addTab(opened document.Opened, preview bool) *openDocument {
	e := w.add(editor.Open(opened))
	if !preview {
		return e
	}
	t := w.tabs
	for i, old := range w.entries {
		if old.docID != t.preview {
			continue
		}
		if !old.doc.Dirty() && old.writes.done == nil && old.writes.failure == nil {
			w.forgetViews(old)
			w.closeSource(old)
			w.points.discard(old.doc.Path())
			w.entries[i] = e
			w.entries = slices.Delete(w.entries, len(w.entries)-1, len(w.entries))
			t.forget(old, false)
		}
		break
	}
	t.preview = e.docID
	return e
}

func (w *Workbench) closeTab(e *openDocument) {
	if !slices.Contains(w.entries, e) {
		return
	}
	items := []*openDocument{e}
	w.beginBatch("Close document?", items, func() { w.removeDocuments(items) })
}

func (w *Workbench) closeOtherTabs() {
	items := slices.DeleteFunc(slices.Clone(w.entries), func(e *openDocument) bool { return e == w.openDocument })
	if len(items) > 0 {
		w.beginBatch("Close other tabs?", items, func() { w.removeDocuments(items) })
	}
}

// Removing background tabs must not change the active editor or debug source.
func (w *Workbench) removeDocuments(items []*openDocument) {
	closing := make(map[*openDocument]bool, len(items))
	for _, e := range items {
		closing[e] = true
		w.files.conflicts = slices.DeleteFunc(w.files.conflicts, func(x *openDocument) bool { return x == e })
	}
	remaining := slices.DeleteFunc(slices.Clone(w.entries), func(e *openDocument) bool { return closing[e] })
	next := w.openDocument
	if closing[next] {
		next = nil
		if len(remaining) > 0 {
			next = remaining[min(slices.Index(w.entries, w.openDocument), len(remaining)-1)]
		}
	}
	remove := func() {
		for _, e := range items {
			w.forgetViews(e)
			w.closeSource(e)
			if e.doc.Path() != "" || e == w.openDocument {
				w.points.discard(e.doc.Path())
			}
			if e != w.openDocument {
				w.tabs.forget(e, true)
			}
		}
		if closing[w.openDocument] {
			w.tabs.forget(w.openDocument, true)
		}
		w.entries = remaining
		if next == nil {
			next = w.add(editor.NewUntitled())
		}
		w.activate(next)
		w.draftsChanged()
		w.files.status = "Documents closed"
	}
	if next == w.openDocument {
		remove()
		return
	}
	var path string
	var stamp document.Stamp
	if next != nil {
		path, stamp = next.doc.Path(), next.doc.DiskStamp()
	}
	w.switchDebugSource(path, stamp, remove)
}
