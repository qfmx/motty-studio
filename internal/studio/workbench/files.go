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
			w.setDocument(editor.Open(*result.opened))
			if result.offset > 0 {
				source, _ := w.doc.SourceSnapshot()
				w.doc.RevealSource(source, result.offset)
			}
			w.files.status = "Opened " + w.doc.Path()
		case result.saved.Path() != "":
			if result.saved.Path() != w.doc.Path() {
				w.stopDebug()
			}
			w.doc.MarkSaved(result.saved)
			w.publishSource(true)
			w.files.status = "Saved " + result.saved.Path()
			if result.after != nil {
				result.after()
			}
		case result.diff != nil:
			w.files.diff = result.diff
			w.files.comparing = true
			w.files.status = "Comparing disk and unsaved text"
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
	if w.files.busy {
		return
	}
	w.files.conflict, w.files.comparing = false, false
	w.files.diff = nil
	w.replaceEditor("Close Studio?", func() {
		w.stopDebug()
		allow()
	})
	if w.files.confirm {
		w.files.wake()
	}
}

func (w *Workbench) setDocument(doc *editor.Editor) {
	w.stopDebug()
	w.unobserveSource()
	w.doc, w.focusNext = doc, editorPane
	w.docID++
	w.observeSource()
}

func (w *Workbench) newDocument() {
	w.replaceEditor("Create a new document?", func() {
		w.setDocument(editor.NewUntitled())
		w.files.status = "New document"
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
