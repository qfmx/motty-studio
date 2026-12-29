package workbench

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"motty/internal/studio/document"
	"motty/internal/studio/editor"
)

// The table is window-thread owned. The embedded entry is the selection,
// never a second copy of a document. IDs survive focus changes, not reopen.
type documentTable struct {
	*openDocument
	entries            []*openDocument
	generation, nextID int
	lookup             windowJob[identityResult]
	reading            windowJob[fileResult]
	requested          string
	loading            document.Identity
	read               func(string) (document.Opened, error)
}

type openDocument struct {
	docID          int
	doc            *editor.Editor
	writes         saveQueue
	untitledPoints breakpointFile
}

func (e *openDocument) label() string {
	if e.doc.Path() == "" {
		return fmt.Sprintf("%s #%d", e.doc.Name(), e.docID)
	}
	return e.doc.Path()
}

func (t *documentTable) find(id document.Identity) *openDocument {
	for _, e := range t.entries {
		if id.Same(e.doc.Base().Identity()) {
			return e
		}
	}
	return nil
}

func (t *documentTable) add(view *editor.Editor) *openDocument {
	t.nextID++
	e := &openDocument{docID: t.nextID, doc: view}
	t.entries = append(t.entries, e)
	return e
}

func (w *Workbench) resetDocuments(view *editor.Editor) {
	w.cancelOpen()
	w.generation++
	w.entries = nil
	w.openDocument = w.add(view)
	w.focusNext = editorPane
	w.observeSource()
}

func (w *Workbench) selectDocument(e *openDocument) {
	if w.files.busy || w.files.batch != nil || !slices.Contains(w.entries, e) {
		return
	}
	w.cancelOpen()
	if e == w.openDocument {
		w.focusNext = editorPane
		return
	}
	w.switchDebugSource(e.doc.Path(), e.doc.DiskStamp(), func() { w.activate(e) })
}

func (w *Workbench) activate(e *openDocument) {
	w.focusNext = editorPane
	if e == w.openDocument {
		return
	}
	w.unobserveSource()
	w.doc.ClearServiceDiagnostics()
	w.doc.SetExecutionLine(0)
	w.doc.Detach()
	if w.doc.Path() == "" {
		w.untitledPoints = w.points.files[""]
		w.points.put(breakpointFile{})
	}
	w.openDocument = e
	w.doc.Activate()
	if w.doc.Path() == "" {
		w.points.put(e.untitledPoints)
	}
	w.applyEditorPreferences()
	w.activateBreakpoints()
	w.observeSource()
	if w.debug.cancel != nil && !w.debug.stopping {
		w.showFrame()
	}
}

// Closing the active source may select a file outside the paused debug
// scope. Ask before removing anything, just as for an explicit navigation.
func (w *Workbench) removeDocuments(items []*openDocument) {
	var remaining []*openDocument
	if len(items) != len(w.entries) {
		remaining = slices.DeleteFunc(slices.Clone(w.entries), func(e *openDocument) bool { return e == w.openDocument })
	}
	var path string
	var stamp document.Stamp
	if len(remaining) > 0 {
		next := remaining[len(remaining)-1].doc
		path, stamp = next.Path(), next.DiskStamp()
	}
	w.switchDebugSource(path, stamp, func() {
		for _, e := range items {
			if e.doc.Path() != "" || w.openDocument == e {
				w.points.discard(e.doc.Path())
			}
		}
		w.entries = remaining
		if len(w.entries) == 0 {
			w.add(editor.NewUntitled())
		}
		w.activate(w.entries[len(w.entries)-1])
		w.files.status = "Documents closed"
	})
}

func (w *Workbench) newDocument() {
	if w.files.busy || w.files.batch != nil {
		return
	}
	w.cancelOpen()
	w.switchDebugSource("", document.Stamp{}, func() {
		w.activate(w.add(editor.NewUntitled()))
		w.files.status = "New document"
	})
}

type identityResult struct {
	id  document.Identity
	err error
}

func (t *documentTable) cancelOpen() {
	t.lookup.stop()
	t.reading.stop()
	t.requested = ""
	t.loading = document.Identity{}
}

// OpenPath resolves aliases off the UI thread. Only the latest navigation
// may change focus. Each job owns its mailbox; closing an entry or project
// detaches both mailboxes even for uncancellable filesystem operations.
func (w *Workbench) OpenPath(path string) {
	if w.files.busy || w.files.batch != nil || w.files.conflict || w.files.comparing {
		return
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		w.files.status = err.Error()
		return
	}
	if w.requested == absolute {
		return
	}
	w.requested = absolute
	w.files.status = "Opening…"
	startWindowJob(&w.lookup, w.files.wake, func(context.Context) identityResult {
		id, err := document.Identify(absolute)
		return identityResult{id, err}
	})
}

func (w *Workbench) wakeOpen() {
	if w.lookup.done != nil {
		result, ok := w.lookup.poll()
		if !ok {
			return
		}
		if result.err != nil {
			w.cancelOpen()
			w.files.status = "Opening failed: " + result.err.Error()
			return
		}
		id := result.id
		if e := w.find(id); e != nil {
			w.cancelOpen()
			w.showDocument(e, 0)
			return
		}
		if !id.Same(w.loading) {
			w.loading = id
			read := w.read
			startWindowJob(&w.reading, w.files.wake, func(context.Context) fileResult {
				opened, err := read(id.Path)
				return fileResult{opened: &opened, err: err}
			})
		}
	}
	if result, ok := w.reading.poll(); ok {
		w.cancelOpen()
		if result.err != nil {
			w.files.status = "Opening failed: " + result.err.Error()
			return
		}
		w.applyOpened(result)
	}
}

func (w *Workbench) applyOpened(result fileResult) {
	v := result.opened.Version
	if e := w.find(v.Identity()); e != nil {
		w.showDocument(e, result.offset)
		return
	}
	if w.destinationTaken(v.Path()) {
		w.files.status = "Save As still in progress"
		return
	}
	w.switchDebugSource(v.Path(), v.Stamp(), func() {
		w.revealDocument(w.add(editor.Open(*result.opened)), result.offset)
	})
}

func (w *Workbench) showDocument(e *openDocument, offset int) {
	w.switchDebugSource(e.doc.Path(), e.doc.DiskStamp(), func() { w.revealDocument(e, offset) })
}

func (w *Workbench) revealDocument(e *openDocument, offset int) {
	w.activate(e)
	if offset > 0 {
		source, _ := w.doc.SourceSnapshot()
		w.doc.RevealSource(source, offset)
	}
	w.files.status = "Opened " + w.doc.Path()
}
