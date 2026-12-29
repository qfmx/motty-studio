package workbench

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/app"
	"motty/internal/studio/document"
)

// At most one worker and one newer snapshot per document. Repeated Ctrl+S
// coalesces to the newest pending edit, never to a different destination.
type saveQueue struct {
	failure  error
	sequence uint64
	target   string
	done     <-chan saveResult
	pending  *saveRequest
}

type saveRequest struct {
	generation, instance int
	sequence, revision   uint64
	draft                document.Draft
	target               string
	points               breakpointFile
}

type saveResult struct {
	saveRequest
	destination string // Save As preflight only
	version     document.Version
	err         error
}

func (w *Workbench) saving() bool {
	for _, e := range w.entries {
		if e.writes.done != nil {
			return true
		}
	}
	return false
}

func (w *Workbench) destinationTaken(path string) bool {
	for _, e := range w.entries {
		if sameFilePath(e.doc.Path(), path) || sameFilePath(e.writes.target, path) {
			return true
		}
	}
	return false
}

// Save All is non-destructive. Independent files may progress while a
// different writer is blocked. Canceling a picker stops further submissions.
func (w *Workbench) saveAll() {
	for _, e := range w.entries {
		if e.doc.Dirty() && !w.save(e, false) {
			return
		}
	}
}

func (w *Workbench) save(e *openDocument, asNew bool) bool {
	if w.files.busy {
		return false
	}
	draft, revision, ok := e.doc.Freeze()
	if !ok {
		w.files.status = "Finish the active text composition before saving."
		return false
	}
	q := &e.writes
	request := saveRequest{
		generation: w.generation, instance: e.docID, revision: revision,
		draft: draft, points: w.points.files[sourceKey(e.doc.Path())],
	}
	if e.doc.Path() == "" && e != w.openDocument {
		request.points = e.untitledPoints
	}
	if q.done != nil {
		if asNew {
			w.files.status = "Wait for this document to finish saving."
			return false
		}
		q.pending = &request
		return true
	}
	if asNew || e.doc.Path() == "" {
		name := e.doc.Name()
		if asNew && e.doc.Path() != "" {
			ext := filepath.Ext(name)
			name = strings.TrimSuffix(name, ext) + "-copy" + ext
		}
		path, err := app.SaveFile(app.SaveFileOptions{Title: "Save as a new file", SuggestedName: name, ApplicationHandlesOverwrite: true})
		if errors.Is(err, app.ErrCanceled) || path == "" && err == nil {
			w.files.status = "Save canceled"
			return false
		}
		if err == nil {
			path, err = filepath.Abs(path)
		}
		if err != nil {
			w.files.status = fmt.Sprintf("Save picker: %v", err)
			return false
		}
		if w.destinationTaken(path) {
			w.files.status = "Save As destination is already open or reserved"
			return false
		}
		request.target = path
	}
	w.startSave(e, request)
	return true
}

func (w *Workbench) startSave(e *openDocument, request saveRequest) {
	w.tabs.keep(e)
	q := &e.writes
	q.failure = nil
	q.sequence++
	request.sequence = q.sequence
	// The queued edit was frozen before the preceding write established a
	// new baseline. Only advance Base; never re-snapshot the user's text.
	request.draft.Base = e.doc.Base()
	w.files.status = "Saving " + e.label() + "…"
	if request.target != "" {
		done, wake := make(chan saveResult, 1), w.files.wake
		q.done, q.target = done, request.target
		go func() {
			path, err := document.Destination(request.target)
			done <- saveResult{saveRequest: request, destination: path, err: err}
			wake()
		}()
		return
	}
	w.writeDraft(q, request)
}

func (w *Workbench) writeDraft(q *saveQueue, request saveRequest) {
	done := make(chan saveResult, 1)
	q.done, q.target = done, request.target
	write, wake := w.files.write, w.files.wake
	go func() {
		version, err := write(request.draft, request.target)
		done <- saveResult{saveRequest: request, version: version, err: err}
		wake()
	}()
}

func (w *Workbench) wakeSaves() {
	changed := false
	for _, e := range w.entries {
		q := &e.writes
		select {
		case r := <-q.done:
			changed = true
			q.done, q.target = nil, ""
			if r.generation != w.generation || r.instance != e.docID || r.sequence != q.sequence {
				r.err = errors.New("save result does not match the document")
			}
			if r.destination != "" && r.err == nil {
				// Resolve directory junctions and short paths before the writer runs.
				// Keep the final exclusive publish even after the reservation succeeds.
				if !w.destinationTaken(r.destination) {
					r.target = r.destination
					w.writeDraft(q, r.saveRequest)
					continue
				}
				r.err = document.ErrExists
			}
			next := q.pending
			q.pending = nil
			if r.err != nil {
				q.failure = r.err
				w.abortBatch(fmt.Sprintf("Saving %s failed: %v", e.label(), r.err))
				if errors.Is(r.err, document.ErrConflict) {
					w.files.conflicts = append(w.files.conflicts, e)
				}
				continue
			}
			old := e.doc.Path()
			if old != r.version.Path() {
				w.stopDebug()
			}
			e.doc.MarkSaved(r.version, r.draft, r.revision)
			w.savedBreakpoints(e, old, r.points)
			if e == w.openDocument {
				w.publishSource(!e.doc.Dirty())
			}
			w.files.status = "Saved " + e.doc.Path()
			if next != nil && next.revision != r.revision {
				w.startSave(e, *next)
			}
		default:
		}
	}
	if changed && !w.saving() {
		w.advanceBatch()
	}
}
