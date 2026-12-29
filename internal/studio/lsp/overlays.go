package lsp

import (
	"cmp"
	"context"
	"slices"

	"motty/internal/studio/document"
)

// An overlay belongs to one file instance. Only a new revision of that
// file cancels its calls. All fields are protected by Service.mu.
type overlay struct {
	doc        Document
	ctx        context.Context
	cancel     context.CancelFunc
	advertised synchronized // diagnostics may arrive before the write acknowledgement
	sent       synchronized
	latest     Publication
	dirty      bool
}

// Update opens or changes one overlay without affecting other URIs.
func (s *Service) Update(doc Document) { s.UpdateBuffer(doc, doc.Revision != 0) }

// UpdateBuffer supplies the editor's actual save-point state for recovery.
// A nonzero revision alone cannot distinguish an unsaved edit from undo.
func (s *Service) UpdateBuffer(doc Document, dirty bool) { s.submit(doc, false, dirty) }

// Saved records the snapshot actually written, even when a newer edit is live.
func (s *Service) Saved(doc Document) { s.submit(doc, true, false) }

// Focus only affects replay priority; switching tabs is not a wire event.
func (s *Service) Focus(instance uint64) {
	s.mu.Lock()
	s.focused = instance
	s.mu.Unlock()
}

// CloseDocument is instance-scoped: a late close cannot tear down a reopen.
func (s *Service) CloseDocument(id DocumentID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	key := pathKey(id.Path)
	if o := s.documents[key]; o != nil && o.doc.Instance == id.Instance {
		s.remove(key, o)
		s.notifySync()
	}
}

func (s *Service) remove(key string, o *overlay) {
	o.cancel()
	delete(s.documents, key)
	if s.client != nil {
		s.enqueue(syncEvent{doc: Document{DocumentID: o.doc.DocumentID}, close: true})
	} else {
		// A process that has not initialized has no overlay to close.
		s.pending = slices.DeleteFunc(s.pending, func(event syncEvent) bool {
			return event.doc.Instance == o.doc.Instance && event.doc.Path == o.doc.Path
		})
	}
}

func (s *Service) submit(doc Document, save, dirty bool) {
	if doc.Instance == 0 || !s.ContainsPath(doc.Path) {
		return
	}
	key := pathKey(doc.Path)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil || s.status.Phase == "Failed" {
		return
	}
	o := s.documents[key]
	// Studio instance IDs increase on reopen. An old producer cannot
	// replace a later instance at the same path.
	if o != nil && doc.Instance < o.doc.Instance {
		return
	}
	if doc.Language == "" || len(doc.Text) > document.MaxAnalysisBytes {
		if o != nil && (o.doc.Instance != doc.Instance || doc.Revision >= o.doc.Revision) {
			s.remove(key, o)
			s.notifySync()
		}
		return
	}
	if o != nil && !sameDocument(o.doc, doc) {
		s.remove(key, o)
		o = nil
	}
	if o == nil {
		o = &overlay{}
		s.documents[key] = o
	} else if doc.Revision < o.doc.Revision {
		if !save {
			return
		}
		// A slow disk write finished after a later edit. Never roll back the
		// desired revision. Bracket didSave with its exact text and restore the
		// current overlay before allowing a language request through.
		s.enqueue(syncEvent{doc: doc, save: true})
		if s.client != nil {
			s.enqueue(syncEvent{doc: o.doc})
		}
		s.notifySync()
		return
	} else if o.doc.DocumentID == doc.DocumentID && !save {
		return
	}
	if o.doc.DocumentID != doc.DocumentID {
		if o.cancel != nil {
			o.cancel()
		}
		o.ctx, o.cancel = context.WithCancel(s.ctx)
		o.latest = Publication{}
	}
	o.doc = doc
	o.dirty = dirty
	// During startup only save barriers need separate storage. The latest
	// desired text for every live document is already held in documents.
	if s.client != nil || save {
		s.enqueue(syncEvent{doc: doc, save: save})
	}
	s.notifySync()
}

func (s *Service) enqueue(event syncEvent) {
	if s.overflow {
		return
	}
	if !event.save && !event.close {
		// Interleaving edits in another tab need not retain old text. Never
		// coalesce across a lifecycle barrier, including one from another URI.
		for i := len(s.pending) - 1; i >= 0; i-- {
			prior := &s.pending[i]
			if prior.close || prior.save {
				break
			}
			if sameDocument(prior.doc, event.doc) {
				*prior = event
				return
			}
		}
	}
	if len(s.pending) >= maxSyncQueue+len(s.documents) {
		s.overflow = true
		return
	}
	s.pending = append(s.pending, event)
}

func (s *Service) notifySync() {
	s.signal()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Build a fresh connection from live snapshots, not the old wire journal.
// Pending saves made during initialization precede newer edits to that file.
func (s *Service) replay() {
	docs := make([]*overlay, 0, len(s.documents))
	for _, o := range s.documents {
		docs = append(docs, o)
	}
	priority := func(o *overlay) int {
		if o.doc.Instance == s.focused {
			return 0
		}
		if o.dirty {
			return 1
		}
		return 2
	}
	slices.SortFunc(docs, func(a, b *overlay) int {
		if n := cmp.Compare(priority(a), priority(b)); n != 0 {
			return n
		}
		return cmp.Compare(a.doc.Instance, b.doc.Instance)
	})
	saves := make(map[string][]syncEvent)
	for _, event := range s.pending {
		saves[event.doc.Path] = append(saves[event.doc.Path], event)
	}
	s.pending = make([]syncEvent, 0, len(docs)+len(s.pending))
	for _, o := range docs {
		prior := saves[o.doc.Path]
		s.pending = append(s.pending, prior...)
		if len(prior) == 0 || prior[len(prior)-1].doc.DocumentID != o.doc.DocumentID {
			s.pending = append(s.pending, syncEvent{doc: o.doc})
		}
	}
}

func sameDocument(a, b Document) bool {
	return a.Instance == b.Instance && a.Path == b.Path && a.Language == b.Language
}
