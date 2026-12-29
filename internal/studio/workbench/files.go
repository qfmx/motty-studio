package workbench

import (
	"errors"
	"fmt"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/ui/codeeditor"
	"motty/internal/studio/document"
)

type fileState struct {
	status    string
	busy      bool
	done      chan fileResult
	wake      func()
	confirm   bool
	batch     *documentBatch
	write     func(document.Draft, string) (document.Version, error)
	conflicts []*openDocument
	prompt    string
	conflict  bool
	comparing bool
	diff      *codeeditor.Diff
}

type fileResult struct {
	preview bool
	verb    string
	err     error
	opened  *document.Opened
	offset  int // optional caret location after opening
	diff    *codeeditor.Diff
	after   func()
}

func (w *Workbench) runFile(verb string, do func() fileResult) {
	w.cancelOpen()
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
	if items, ok := w.structure.job.poll(); ok {
		w.structure.items = items
	}
	w.wakeSaves()
	w.wakeFolder()
	w.wakeTree()
	w.wakeOpen()
	w.wakeWatch()
	w.wakeSearch()
	w.wakeConsoles()
	w.wakeDiscovery()
	select {
	case result := <-w.files.done:
		w.files.busy = false
		w.focusNext = editorPane
		switch {
		case result.err != nil:
			w.files.status = fmt.Sprintf("%s failed: %v", result.verb, result.err)
		case result.opened != nil:
			w.applyOpened(result)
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

func (w *Workbench) compareDisk(e *openDocument) {
	path, local := e.doc.Path(), e.doc.Text()
	read := w.diskReader(path)
	w.runFile("Comparing", func() fileResult {
		disk, err := read()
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

// All open routes, including Go definitions, arrive here after resolution.
// A cancelled navigation must leave both the editor and the session intact.
func (w *Workbench) switchDebugSource(path string, stamp document.Stamp, apply func()) {
	if w.doc.Composing() {
		w.files.status = "Finish the active text composition before switching documents."
		return
	}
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
