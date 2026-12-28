package workbench

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/ui/codeeditor"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
)

type fileState struct {
	status    string
	busy      bool
	done      chan fileResult
	wake      func()
	confirm   bool
	pending   func()
	prompt    string
	conflict  bool
	comparing bool
	diff      *codeeditor.Diff
}

type fileResult struct {
	verb   string
	err    error
	opened *document.Opened
	offset int // optional caret location after opening
	saved  document.Version
	diff   *codeeditor.Diff
	after  func()
}

func (w *Workbench) runFile(verb string, do func() fileResult) {
	w.files.busy, w.files.status = true, verb+"…"
	results, wake := w.files.done, w.files.wake
	go func() {
		result := do()
		result.verb = verb
		results <- result
		wake()
	}()
}

// Wake applies available worker results on the window thread without waiting.
func (w *Workbench) Wake() {
	w.wakeFolder()
	select {
	case result := <-w.files.done:
		w.files.busy = false
		w.focusNext = editorPane
		switch {
		case errors.Is(result.err, document.ErrConflict) && result.verb == "Saving":
			w.files.status = "Save blocked: the file changed on disk."
			w.files.conflict = true
		case result.err != nil:
			w.files.status = fmt.Sprintf("%s failed: %v", result.verb, result.err)
		case result.opened != nil:
			w.applyOpened(result)
		case result.saved.Path() != "":
			if result.saved.Path() != w.doc.Path() {
				w.stopDebug()
			}
			old := w.doc.Path()
			w.doc.MarkSaved(result.saved)
			w.savedBreakpoints(old)
			w.publishSource(true)
			w.files.status = "Saved " + result.saved.Path()
		case result.diff != nil:
			w.files.diff = result.diff
			w.files.comparing = true
			w.files.status = "Comparing disk and unsaved text"
		}
		if result.err == nil && result.after != nil {
			result.after()
		}
	default:
	}
	w.wakeLanguage()
	w.wakeDebug()
}

func (w *Workbench) replaceEditor(prompt string, replace func()) {
	if w.files.busy {
		return
	}
	if !w.doc.Dirty() {
		replace()
		return
	}
	w.files.prompt, w.files.pending, w.files.confirm = prompt, replace, true
}

// RequestClose is shared by the native close button and macOS Quit.
func (w *Workbench) RequestClose(allow func()) {
	w.cancelCheck()
	w.folder.trustPrompt, w.folder.toolsPrompt = false, false
	w.prefs.dialog.open, w.prefs.paletteOpen, w.prefs.recentOpen = false, false, false
	if w.files.busy {
		return
	}
	w.files.conflict, w.files.comparing = false, false
	w.files.diff = nil
	w.replaceEditor("Close Studio?", func() {
		w.flushBreakpointChanges(func() { w.stopDebug(); allow() })
	})
	if w.files.confirm {
		w.files.wake()
	}
}

func (w *Workbench) setDocument(doc *editor.Editor) {
	w.points.discard(w.doc.Path())
	w.unobserveSource()
	w.doc, w.focusNext = doc, editorPane
	w.docID++
	w.applyEditorPreferences()
	w.activateBreakpoints()
	w.observeSource()
	if w.debug.cancel != nil && !w.debug.stopping {
		w.showFrame()
	}
}

func (w *Workbench) newDocument() {
	w.replaceEditor("Create a new document?", func() {
		w.switchDebugSource("", document.Stamp{}, func() {
			w.setDocument(editor.NewUntitled())
			w.files.status = "New document"
		})
	})
}

func (w *Workbench) chooseOpen() {
	if w.files.busy {
		return
	}
	paths, err := app.OpenFiles(app.OpenFileOptions{Title: "Open document"})
	if errors.Is(err, app.ErrCanceled) {
		return
	}
	if err != nil || len(paths) != 1 {
		w.files.status = fmt.Sprintf("Open picker: %v", err)
		return
	}
	w.OpenPath(paths[0])
}

// OpenPath asks to replace the active editor with a local file. Call it on the
// window thread, after the window has installed its invalidator.
func (w *Workbench) OpenPath(path string) {
	w.replaceEditor("Open another document?", func() { w.openPath(path) })
	if w.files.confirm {
		w.files.wake()
	}
}

func (w *Workbench) openPath(path string) {
	w.runFile("Opening", func() fileResult {
		opened, err := document.Open(path)
		return fileResult{opened: &opened, err: err}
	})
}

func (w *Workbench) save(asNew bool, after func()) {
	if w.files.busy {
		return
	}
	draft, valid := w.doc.Snapshot()
	if !valid {
		w.files.status = "Finish the active text composition before saving."
		return
	}
	newPath := ""
	if asNew || w.doc.Path() == "" {
		name := w.doc.Name()
		if asNew && w.doc.Path() != "" {
			ext := filepath.Ext(name)
			name = strings.TrimSuffix(name, ext) + "-copy" + ext
		}
		path, err := app.SaveFile(app.SaveFileOptions{
			Title: "Save as a new file", SuggestedName: name, ApplicationHandlesOverwrite: true,
		})
		if errors.Is(err, app.ErrCanceled) {
			return
		}
		if err != nil || path == "" {
			w.files.status = fmt.Sprintf("Save picker: %v", err)
			return
		}
		newPath = path
	}
	w.runFile("Saving", func() fileResult {
		version, err := draft.Save(newPath)
		return fileResult{saved: version, err: err, after: after}
	})
}

func (w *Workbench) compareDisk() {
	path, local := w.doc.Path(), w.doc.Text()
	w.runFile("Comparing", func() fileResult {
		disk, err := document.Open(path)
		if err != nil {
			return fileResult{err: err}
		}
		if len(disk.Value)+len(local) > 512<<10 {
			return fileResult{err: errors.New("comparison is limited to 512 KiB of combined text; use Save As to keep a copy")}
		}
		return fileResult{diff: &codeeditor.Diff{Snapshot: components.CodeDiffSnapshot{
			Result: components.DiffCodeLines(disk.Value, local), Value: local, ReadOnly: true,
			VerticalScrollbarID: codeeditor.Shown, HorizontalScrollbarID: codeeditor.Shown,
		}}}
	})
}

func (w *Workbench) applyOpened(result fileResult) {
	v := result.opened.Version
	w.switchDebugSource(v.Path(), v.Stamp(), func() {
		w.setDocument(editor.Open(*result.opened))
		if result.offset > 0 {
			source, _ := w.doc.SourceSnapshot()
			w.doc.RevealSource(source, result.offset)
		}
		w.files.status = "Opened " + w.doc.Path()
	})
}

// All open routes, including Go definitions, arrive here after resolution.
// A cancelled navigation must leave both the editor and the session intact.
func (w *Workbench) switchDebugSource(path string, stamp document.Stamp, apply func()) {
	d := &w.debug
	if d.cancel == nil || d.stopping {
		apply()
		return
	}
	key := sourceKey(path)
	previous, seen := d.opened[key]
	if d.config.CanDebug(path) && !stamp.ModifiedAfter(d.launched) && (!seen || previous.Matches(stamp)) {
		d.opened[key] = stamp
		apply()
		return
	}
	w.bpView.leave = true
	w.bpView.navigate = func() { w.stopDebug(); apply() }
}
