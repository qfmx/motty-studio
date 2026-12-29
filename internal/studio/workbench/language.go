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
	diagnostics          windowJob[diagnosticReply]
	publication          uint64
	completionDoc        lsp.DocumentID
	completionGeneration uint64
	appliedDoc           lsp.DocumentID
	generation           uint64
}

// AttachLanguage installs an explicitly configured session on the window
// thread. The application owns its lifetime. Nothing starts by default.
func (w *Workbench) AttachLanguage(service *lsp.Service) {
	w.unobserveSource()
	if current := w.language.service; current != nil && current != service {
		current.Update(lsp.Document{})
	}
	w.doc.ClearServiceDiagnostics()
	w.language = languageState{service: service}
	w.observeSource()
}

func (w *Workbench) unobserveSource() {
	w.doc.DismissCompletion()
	w.doc.OnDebugKey, w.doc.OnBreakpointsChanged, w.doc.OnEditBreakpoint = nil, nil, nil
	w.doc.OnSourceChanged, w.doc.OnCompletion, w.doc.OnCompletionDismissed, w.doc.OnDefinition, w.doc.CompletionValid = nil, nil, nil, nil, nil
	w.language.completion.stop()
	w.language.definition.stop()
	w.language.diagnostics.stop()
	w.language.appliedDoc = lsp.DocumentID{}
}

func (w *Workbench) observeSource() {
	w.doc.OnEditBreakpoint = w.editGutterBreakpoint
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
		w.publishSource(false)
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
		w.publishSource(false)
	}
}

func (w *Workbench) documentID(snapshot editor.SourceSnapshot) lsp.DocumentID {
	return lsp.DocumentID{Path: w.doc.Path(), Instance: uint64(w.docID) + 1, Revision: snapshot.Revision()}
}

func (w *Workbench) publishSource(saved bool) {
	service := w.language.service
	if service == nil {
		return
	}
	if w.doc.Path() == "" || !w.doc.IsGo() {
		service.Update(lsp.Document{})
		return
	}
	snapshot, committed := w.doc.SourceSnapshot()
	if !committed {
		return // native preedit never leaves the buffer
	}
	doc := lsp.Document{DocumentID: w.documentID(snapshot), Language: "go", Text: snapshot.Value}
	if saved {
		service.Saved(doc)
	} else {
		service.Update(doc)
	}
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
	if state.appliedDoc.Instance != 0 && !service.HasConnection(state.generation) {
		w.doc.ClearServiceDiagnostics()
		state.appliedDoc = lsp.DocumentID{}
	}
	snapshot, ok := w.doc.SourceSnapshot()
	if !ok || !w.doc.IsGo() || w.doc.Path() == "" {
		return
	}
	if publication, ok := service.DiagnosticsAfter(state.publication); ok && publication.Document == w.documentID(snapshot) {
		state.publication = publication.Sequence
		startWindowJob(&state.diagnostics, w.files.wake, func(context.Context) diagnosticReply {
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
	if reply, ok := state.diagnostics.poll(); ok && reply.err == nil {
		p := reply.publication
		if service.IsCurrent(p.Document, p.Generation) && w.doc.SetServiceDiagnostics(reply.source, reply.batch) {
			state.appliedDoc, state.generation = p.Document, p.Generation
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
		if sameFilePath(target.Path, w.doc.Path()) {
			if offset, err := lsp.OffsetAt(reply.cursor.Source.Value, target.Position, encoding); err == nil && w.doc.RevealSource(reply.cursor.Source, offset) {
				w.focusNext, w.files.status = editorPane, "Go definition: "+w.doc.Name()
				return
			}
			continue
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
