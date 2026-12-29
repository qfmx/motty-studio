package workbench

import (
	"slices"

	"motty/internal/studio/editor"
)

// Collect all decisions before saving. Discard has no effect until the
// final revision check and any project-specific barriers succeed.
type documentBatch struct {
	items  []decision
	asked  int
	finish func()
}

type decision struct {
	entry    *openDocument
	revision uint64
	save     bool
}

func (w *Workbench) beginBatch(prompt string, entries []*openDocument, finish func()) {
	if w.files.busy || w.files.batch != nil || w.files.conflict {
		return
	}
	w.cancelOpen()
	w.DismissCompletion()
	b := &documentBatch{finish: finish}
	for _, e := range entries {
		if e.doc.Composing() {
			w.files.status = "Finish text composition before continuing."
			return
		}
		b.items = append(b.items, decision{entry: e, revision: e.doc.Revision()})
	}
	w.files.batch, w.files.prompt = b, prompt
	if !w.saving() {
		w.advanceBatch()
	}
}

func (w *Workbench) abortBatch(status string) {
	w.files.batch = nil
	w.files.confirm = false
	w.files.status = status
}

func (w *Workbench) decide(save bool) {
	b := w.files.batch
	if b == nil || b.asked >= len(b.items) {
		return
	}
	b.items[b.asked].save = save
	b.asked++
	w.files.confirm = false
	w.advanceBatch()
}

func (w *Workbench) advanceBatch() {
	b := w.files.batch
	if b == nil {
		return
	}
	for _, item := range b.items {
		if item.entry.doc.Composing() || item.entry.doc.Revision() != item.revision {
			w.abortBatch("Document edited while waiting. Review changes and try again.")
			return
		}
	}
	for b.asked < len(b.items) {
		item := &b.items[b.asked]
		if item.entry.doc.Dirty() {
			w.files.confirm = true
			w.files.wake()
			return
		}
		b.asked++
	}
	for i := range b.items {
		item := &b.items[i]
		if item.save {
			item.save = false
			if !w.save(item.entry, false) {
				w.abortBatch(w.files.status)
			}
			return
		}
	}
	w.files.batch = nil
	b.finish()
}

func (w *Workbench) closeDocuments(all bool) {
	if !all {
		if w.groups != nil {
			w.closeView(w.groups.side, w.openDocument)
			return
		}
		w.closeTab(w.openDocument)
		return
	}
	items := slices.Clone(w.entries)
	w.beginBatch("Close all documents?", items, func() { w.removeDocuments(items) })
}

// RequestClose is shared by the native close button and macOS Quit.
func (w *Workbench) RequestClose(allow func()) {
	w.cancelCheck()
	w.folder.trustPrompt, w.folder.toolsPrompt = false, false
	w.prefs.dialog.open, w.prefs.paletteOpen, w.prefs.recentOpen = false, false, false
	w.fileOp = operationDialog{}
	w.search.stop()
	w.search.open = false
	w.files.comparing = false
	w.files.diff = nil
	w.beginBatch("Close Studio?", w.entries, func() {
		w.flushBreakpointChanges(func() {
			finish := func() { w.cleanExit = true; allow() }
			if !w.detachBefore(finish) {
				w.stopDebug()
				finish()
			}
		})
	})
	w.files.wake()
}

func (w *Workbench) reload(e *openDocument) {
	w.beginBatch("Reload from disk?", []*openDocument{e}, func() {
		path := e.doc.Path()
		read := w.diskReader(path)
		w.runFile("Reloading", func() fileResult {
			opened, err := read()
			return fileResult{err: err, after: func() {
				if other := w.find(opened.Version.Identity()); other != nil && other != e {
					w.files.status = "File already open in another document"
					return
				}
				w.stopDebug()
				w.points.discard(path)
				w.closeSource(e)
				w.tabs.forget(e, false)
				w.nextID++
				next := &openDocument{docID: w.nextID, doc: editor.Open(opened)}
				w.entries[slices.Index(w.entries, e)] = next
				w.reloadViews(e, next)
				w.activate(next)
				w.draftsChanged()
				w.files.status = "Reloaded " + path
			}}
		})
	})
}
