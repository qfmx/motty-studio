package lsp

import (
	"context"
	"errors"
	"math"

	"motty/internal/studio/toolprocess"
)

// Only the connection writer accesses this map. Wire versions never repeat
// within a connection, including close/reopen of the same URI.
type wireSession struct {
	service *Service
	c       *client
	caps    capabilities
	docs    map[string]wireDocument
	version int
}

type wireDocument struct {
	doc     Document
	uri     string
	version int
	inSync  bool
}

func (w *wireSession) advertise(key string, doc synchronized) {
	s := w.service
	s.mu.Lock()
	if o := s.documents[key]; o != nil && o.doc.Instance == doc.id.Instance {
		o.advertised = doc
	}
	s.mu.Unlock()
}

func (w *wireSession) apply(ctx context.Context, event syncEvent) error {
	doc := event.doc
	key := pathKey(doc.Path)
	prior, exists := w.docs[key]
	if event.close {
		if exists && prior.doc.Instance == doc.Instance {
			return w.closeDocument(ctx, key)
		}
		return nil
	}
	if err := checkText(doc.Text); err != nil {
		return err
	}
	opening := !exists || !sameDocument(prior.doc, doc)
	if opening {
		if exists {
			if err := w.closeDocument(ctx, key); err != nil {
				return err
			}
		}
		uri, err := FileURI(doc.Path)
		if err != nil {
			return err
		}
		prior = wireDocument{uri: uri}
	}
	change := opening || prior.doc.Revision != doc.Revision || prior.doc.Text != doc.Text
	version := prior.version
	if change {
		if w.version == math.MaxInt32 {
			return errors.New("LSP document version exhausted")
		}
		w.version++
		version = w.version
	}
	next := synchronized{doc.DocumentID, prior.uri, version}
	id := textDocument{URI: prior.uri}
	versioned := versionedDocument{id, version}
	switch {
	case opening && w.caps.OpenClose:
		w.advertise(key, next)
		if err := w.c.notify(ctx, "textDocument/didOpen", documentParams[documentItem]{documentItem{versioned, doc.Language, doc.Text}}); err != nil {
			return err
		}
	case change && w.caps.Change != syncNone:
		edit := contentChange{Text: doc.Text}
		if w.caps.Change == syncIncremental && !opening {
			edit = incrementalChange(prior.doc.Text, doc.Text, w.caps.Encoding)
		}
		// With no didOpen capability, the first change carries the full
		// content so it does not assume the server's disk baseline.
		w.advertise(key, next)
		params := struct {
			documentParams[versionedDocument]
			Changes [1]contentChange `json:"contentChanges"`
		}{documentParams[versionedDocument]{versioned}, [1]contentChange{edit}}
		if err := w.c.notify(ctx, "textDocument/didChange", params); err != nil {
			return err
		}
	case change:
		// Without a change notification we cannot promise later requests
		// see this snapshot, even if the server can read the file itself.
		next.uri = ""
		w.advertise(key, next)
	default:
		if prior.inSync {
			w.advertise(key, next)
		} else {
			next.uri = ""
		}
	}
	w.docs[key] = wireDocument{doc, prior.uri, version, next.uri != ""}
	if event.save && w.caps.Save {
		params := struct {
			documentParams[textDocument]
			Text *string `json:"text,omitempty"`
		}{documentParams[textDocument]{id}, nil}
		if w.caps.SaveText {
			params.Text = &doc.Text
		}
		if err := w.c.notify(ctx, "textDocument/didSave", params); err != nil {
			return err
		}
	}
	s := w.service
	s.mu.Lock()
	if o := s.documents[key]; o != nil && o.doc.Instance == doc.Instance {
		o.sent = next
	}
	s.mu.Unlock()
	return nil
}

func (w *wireSession) closeDocument(ctx context.Context, key string) error {
	prior := w.docs[key]
	delete(w.docs, key)
	if prior.uri != "" && w.caps.OpenClose {
		return w.c.notify(ctx, "textDocument/didClose", documentParams[textDocument]{textDocument{prior.uri}})
	}
	return nil
}

func (w *wireSession) shutdown(process *toolprocess.Process, queued []syncEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	for _, event := range queued {
		if err := w.apply(ctx, event); err != nil {
			return
		}
	}
	for key := range w.docs {
		if err := w.closeDocument(ctx, key); err != nil {
			return
		}
	}
	if _, err := w.c.call(ctx, "shutdown", nil); err != nil {
		return
	}
	_ = w.c.notify(ctx, "exit", nil)
	select {
	case <-process.Done():
	case <-ctx.Done():
	}
}
