package workbench

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/vivaui/viva/text"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
	"motty/internal/studio/languages/golang"
	"motty/internal/studio/lsp"
)

type completionReply struct {
	request editor.CompletionRequest
	result  lsp.Result
	items   []editor.CompletionItem
	err     error
}

type definitionReply struct {
	cursor editor.CursorSnapshot
	result lsp.Result
	target []golang.Location
	err    error
}

type diagnosticReply struct {
	source      editor.SourceSnapshot
	publication lsp.Publication
	batch       []editor.Diagnostic
	err         error
}

type languageState struct {
	service              *lsp.Service
	completion           windowJob[completionReply]
	definition           windowJob[definitionReply]
	completionDoc        lsp.DocumentID
	completionGeneration uint64
}

// Diagnostic workers and cursors survive changes of keyboard focus. Only
// closing this entry, changing its source or losing the connection ends them.
type documentAnalysis struct {
	id          lsp.DocumentID
	diagnostics windowJob[diagnosticReply]
	publication uint64
	generation  uint64
	paused      bool
}

// AttachLanguage installs an explicitly configured session on the window
// thread. The application owns its lifetime. Nothing starts by default.
func (w *Workbench) AttachLanguage(service *lsp.Service) {
	w.unobserveSource()
	if w.language.service != service {
		for _, e := range w.entries {
			w.closeSource(e)
		}
	}
	w.language = languageState{service: service}
	w.observeSource()
	for _, e := range w.entries {
		if e != w.openDocument {
			w.syncSource(e, nil)
		}
	}
}

func (w *Workbench) unobserveSource() {
	w.doc.DismissCompletion()
	w.doc.OnFindKey = nil
	w.doc.OnDebugKey, w.doc.OnBreakpointsChanged, w.doc.OnEditBreakpoint = nil, nil, nil
	w.doc.OnSourceChanged, w.doc.OnCompletion, w.doc.OnCompletionDismissed, w.doc.OnDefinition, w.doc.CompletionValid = nil, nil, nil, nil, nil
	w.language.completion.stop()
	w.language.definition.stop()
	w.language.completionDoc = lsp.DocumentID{}
}

func (w *Workbench) observeSource() {
	w.doc.OnEditBreakpoint = w.editGutterBreakpoint
	w.doc.OnFindKey = w.findKey
	w.doc.OnBreakpointsChanged = func() { w.captureBreakpoints(true) }
	w.doc.OnSourceChanged = func() {
		if w.doc.Composing() {
			return
		}
		if w.doc.Dirty() {
			w.tabs.keep(w.openDocument)
		}
		// Consume the edit journal before stopDebug resets the gutter bindings.
		w.trackBreakpointEdits()
		w.debugSourceChanged()
		w.syncSource(w.openDocument, nil)
	}
	if w.debug.config != nil {
		w.doc.OnDebugKey = w.debugKey
	}
	if w.language.service != nil {
		w.doc.OnCompletion = w.requestCompletion
		w.doc.OnCompletionDismissed = func() {
			w.language.completion.stop()
			w.language.completionDoc = lsp.DocumentID{}
		}
		w.doc.CompletionValid = func() bool {
			state := &w.language
			return state.completionDoc.Instance == 0 || state.service.IsCurrent(state.completionDoc, state.completionGeneration)
		}
		w.doc.OnDefinition = w.requestDefinition
		w.language.service.Focus(uint64(w.docID) + 1)
		w.syncSource(w.openDocument, nil)
	}
}

func (e *openDocument) documentID(snapshot editor.SourceSnapshot) lsp.DocumentID {
	return lsp.DocumentID{Path: e.doc.Path(), Instance: uint64(e.docID) + 1, Revision: snapshot.Revision()}
}

func (w *Workbench) closeSource(e *openDocument) {
	a := &e.analysis
	if service := w.language.service; service != nil && a.id.Instance != 0 {
		service.CloseDocument(a.id)
	}
	a.diagnostics.stop()
	e.doc.ClearServiceDiagnostics()
	*a = documentAnalysis{}
}

func (w *Workbench) syncSource(e *openDocument, saved *saveResult) {
	service := w.language.service
	if service == nil {
		return
	}
	path := e.doc.Path()
	a := &e.analysis
	eligible := strings.EqualFold(filepath.Ext(path), ".go") && service.ContainsPath(path)
	paused := eligible && e.doc.Large()
	if a.id.Instance != 0 && (a.id.Path != path || !eligible || paused) {
		w.closeSource(e)
	}
	a.paused = paused
	if !eligible || paused {
		return
	}
	// Text is the committed buffer even if a save completes during preedit.
	id := lsp.DocumentID{Path: path, Instance: uint64(e.docID) + 1, Revision: e.doc.Revision()}
	if a.id != id {
		a.diagnostics.stop()
		e.doc.ClearServiceDiagnostics()
		a.id = id
	} else if saved == nil {
		return
	}
	if saved != nil && len(saved.draft.Value) <= document.MaxAnalysisBytes {
		disk := id
		disk.Revision = saved.revision
		service.Saved(lsp.Document{DocumentID: disk, Language: "go", Text: saved.draft.Value})
		if disk == id {
			return
		}
	}
	service.UpdateBuffer(lsp.Document{DocumentID: id, Language: "go", Text: e.doc.Text()}, e.doc.Dirty())
}

func (w *Workbench) requestCompletion(request editor.CompletionRequest) bool {
	service := w.language.service
	doc := w.documentID(request.Source)
	if !service.ContainsPath(doc.Path) || len(request.Source.Value) > document.MaxAnalysisBytes || service.Status().Phase == "Failed" {
		return false
	}
	startWindowJob(&w.language.completion, w.files.wake, func(ctx context.Context) completionReply {
		result, err := golang.At(ctx, service, doc, request.Source.Value, request.Caret, "textDocument/completion")
		reply := completionReply{request: request, result: result, err: err}
		if err != nil {
			return reply
		}
		candidates, err := golang.Completions(result, request.Source.Value, golang.Span{Start: request.Word.Start, End: request.Word.End})
		reply.err = err
		for _, item := range candidates {
			candidate := editor.CompletionItem{Label: item.Label, Detail: item.Detail, InsertText: item.Edit.Text,
				Replace: text.Span{Start: item.Edit.Start, End: item.Edit.End}}
			for _, edit := range item.Additional {
				candidate.Additional = append(candidate.Additional, editor.SourceEdit{Span: text.Span{Start: edit.Start, End: edit.End}, Text: edit.Text})
			}
			reply.items = append(reply.items, candidate)
		}
		return reply
	})
	return true
}

func (w *Workbench) requestDefinition(cursor editor.CursorSnapshot) {
	service := w.language.service
	doc := w.documentID(cursor.Source)
	if w.files.busy || w.files.batch != nil || len(cursor.Source.Value) > document.MaxAnalysisBytes || !service.ContainsPath(doc.Path) {
		return
	}
	// A definition can require loading a second module before the first jump.
	startTimedJob(&w.language.definition, w.files.wake, 45*time.Second, func(ctx context.Context) definitionReply {
		result, err := golang.At(ctx, service, doc, cursor.Source.Value, cursor.Offset, "textDocument/definition")
		reply := definitionReply{cursor: cursor, result: result, err: err}
		if err == nil {
			reply.target, reply.err = golang.Definitions(result.Value)
		}
		return reply
	})
}

func (w *Workbench) wakeLanguage() {
	state := &w.language
	service := state.service
	if service == nil {
		return
	}
	if state.completionDoc.Instance != 0 && !service.IsCurrent(state.completionDoc, state.completionGeneration) {
		w.doc.DismissCompletion()
	}
	if reply, ok := state.completion.poll(); ok {
		switch {
		case reply.err == nil && service.IsCurrent(reply.result.Document, reply.result.Generation):
			if w.doc.ShowCompletions(reply.request, reply.items) && len(reply.items) > 0 {
				state.completionDoc, state.completionGeneration = reply.result.Document, reply.result.Generation
			}
		case reply.err != nil && !errors.Is(reply.err, lsp.ErrStale) && !errors.Is(reply.err, context.Canceled):
			w.doc.UseLocalCompletions(reply.request)
		default:
			w.doc.ShowCompletions(reply.request, nil)
		}
	}
	if reply, ok := state.definition.poll(); ok {
		w.applyDefinition(reply)
	}
	for _, e := range w.entries {
		w.wakeDiagnostics(service, e)
	}
}

func (w *Workbench) wakeDiagnostics(service *lsp.Service, e *openDocument) {
	a := &e.analysis
	if a.id.Instance == 0 {
		return
	}
	if a.generation != 0 && !service.HasConnection(a.generation) {
		e.doc.ClearServiceDiagnostics()
		a.generation = 0
	}
	if e.doc.Composing() {
		return
	}
	if publication, ok := service.DiagnosticsFor(a.id, a.publication); ok {
		snapshot, ok := e.doc.SourceSnapshot()
		if !ok || e.documentID(snapshot) != publication.Document {
			return
		}
		a.publication = publication.Sequence
		startWindowJob(&a.diagnostics, w.files.wake, func(context.Context) diagnosticReply {
			items, err := golang.Diagnostics(publication, snapshot.Value)
			batch := make([]editor.Diagnostic, 0, len(items))
			for _, item := range items {
				severity := editor.DiagnosticInfo
				switch item.Severity {
				case 0, 1:
					severity = editor.DiagnosticError
				case 2:
					severity = editor.DiagnosticWarning
				}
				batch = append(batch, editor.Diagnostic{Span: text.Span{Start: item.Start, End: item.End}, Severity: severity, Message: item.Message, Source: item.Source})
			}
			publication.Diagnostics = nil
			return diagnosticReply{snapshot, publication, batch, err}
		})
	}
	if reply, ok := a.diagnostics.poll(); ok && reply.err == nil {
		p := reply.publication
		if service.IsLatest(p) && e.doc.SetServiceDiagnostics(reply.source, reply.batch) {
			a.generation = p.Generation
		}
	}
}

func (w *Workbench) applyDefinition(reply definitionReply) {
	if w.files.busy || w.files.batch != nil || w.files.conflict || w.files.comparing || !w.doc.MatchesCursor(reply.cursor) {
		return
	}
	if reply.err != nil {
		if errors.Is(reply.err, context.DeadlineExceeded) {
			w.files.status = "Go definition timed out; the workspace may still be loading."
		} else if !errors.Is(reply.err, lsp.ErrStale) && !errors.Is(reply.err, context.Canceled) {
			w.files.status = "Go definition request failed; check Services."
		}
		return
	}
	service := w.language.service
	if !service.IsCurrent(reply.result.Document, reply.result.Generation) {
		return
	}
	for _, target := range reply.target {
		if !service.CanOpenDefinition(target.Path) {
			continue
		}
		encoding := reply.result.Encoding
		// gopls positions for an open target refer to its overlay, not the
		// disk file. In particular an unsaved declaration may not exist on disk.
		var opened *openDocument
		for _, e := range w.entries {
			if sameFilePath(target.Path, e.doc.Path()) {
				opened = e
				break
			}
		}
		if opened != nil {
			source, ok := opened.doc.SourceSnapshot()
			if !ok {
				continue
			}
			if opened.analysis.id.Instance == 0 && opened.doc.Dirty() {
				continue
			}
			offset, err := lsp.OffsetAt(source.Value, target.Position, encoding)
			if err != nil {
				continue
			}
			w.switchDebugSource(opened.doc.Path(), opened.doc.DiskStamp(), func() {
				w.tabs.keep(opened)
				w.activate(opened)
				if opened.doc.RevealSource(source, offset) {
					w.files.status = "Go definition: " + opened.doc.Name()
				}
			})
			return
		}
		w.runFile("Opening definition", func() fileResult {
			// Check both the resolved target and the opened version before publishing.
			path, err := filepath.EvalSymlinks(target.Path)
			if err != nil || !service.CanOpenDefinition(path) {
				return fileResult{err: errors.New("definition target is not in the trusted workspace")}
			}
			opened, err := document.Open(path)
			if err != nil {
				return fileResult{err: err}
			}
			if !service.CanOpenDefinition(opened.Version.Path()) {
				return fileResult{err: errors.New("definition target is not in the trusted workspace")}
			}
			value := opened.Value
			if opened.Format.BOM {
				value = "\ufeff" + value // server used the unopened file's disk contents
			}
			offset, err := lsp.OffsetAt(value, target.Position, encoding)
			if opened.Format.BOM && offset != 0 {
				offset -= len("\ufeff")
			}
			return fileResult{opened: &opened, offset: offset, err: err}
		})
		return
	}
	w.files.status = "No Go definition in the trusted workspace."
}

func sameFilePath(a, b string) bool {
	return a == b || (runtime.GOOS == "windows" && strings.EqualFold(a, b))
}
