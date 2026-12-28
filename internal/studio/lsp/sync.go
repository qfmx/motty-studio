package lsp

import (
	"context"
	"errors"
	"math"

	"motty/internal/studio/toolprocess"
)

type wireDocument struct {
	service *Service
	c       *client
	caps    capabilities
	doc     Document
	uri     string
	version int // monotonically increasing for the whole connection, even reopen
	inSync  bool
}

func (w *wireDocument) advertise(doc synchronized) {
	w.service.mu.Lock()
	w.service.advertised = doc
	w.service.mu.Unlock()
}

func (w *wireDocument) settle(doc synchronized) {
	w.service.mu.Lock()
	w.service.sent = doc
	w.service.signal()
	w.service.mu.Unlock()
}

func (w *wireDocument) apply(ctx context.Context, event syncEvent) error {
	doc := event.doc
	if err := checkText(doc.Text); err != nil {
		return err
	}
	opening := !sameDocument(w.doc, doc)
	if opening {
		if err := w.closeDocument(ctx); err != nil {
			return err
		}
		if doc.Instance == 0 {
			return nil
		}
		uri, err := FileURI(doc.Path)
		if err != nil {
			return err
		}
		w.uri = uri
	}
	if doc.Instance == 0 {
		return nil
	}
	change := opening || w.doc.Text != doc.Text
	version := w.version
	if change {
		if version == math.MaxInt32 {
			return errors.New("LSP document version exhausted")
		}
		version++
	}
	next := synchronized{doc.DocumentID, w.uri, version}
	id := textDocument{URI: w.uri}
	versioned := versionedDocument{id, version}
	switch {
	case opening && w.caps.OpenClose:
		w.advertise(next)
		if err := w.c.notify(ctx, "textDocument/didOpen", documentParams[documentItem]{documentItem{versioned, doc.Language, doc.Text}}); err != nil {
			return err
		}
	case change && w.caps.Change != syncNone:
		edit := contentChange{Text: doc.Text}
		if w.caps.Change == syncIncremental && !opening {
			edit = incrementalChange(w.doc.Text, doc.Text, w.caps.Encoding)
		}
		// With no didOpen capability, the first change carries the full
		// content so it does not assume the server's disk baseline.
		w.advertise(next)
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
		w.advertise(synchronized{})
	default:
		if w.inSync {
			w.advertise(next)
		} else {
			next.uri = ""
		}
	}
	w.doc, w.version, w.inSync = doc, version, next.uri != ""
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
	w.settle(next)
	return nil
}

func (w *wireDocument) closeDocument(ctx context.Context) error {
	w.advertise(synchronized{})
	w.settle(synchronized{})
	if w.uri != "" && w.caps.OpenClose {
		if err := w.c.notify(ctx, "textDocument/didClose", documentParams[textDocument]{textDocument{w.uri}}); err != nil {
			return err
		}
	}
	w.doc, w.uri, w.inSync = Document{}, "", false
	return nil
}

func (w *wireDocument) shutdown(process *toolprocess.Process, queued []syncEvent) {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	for _, event := range queued {
		if err := w.apply(ctx, event); err != nil {
			return
		}
	}
	if err := w.closeDocument(ctx); err != nil {
		return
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
