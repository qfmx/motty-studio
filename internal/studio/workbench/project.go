package workbench

import (
	"context"
	"errors"
	"fmt"

	"github.com/vivaui/viva/app"
	"motty/internal/studio/editor"
	"motty/internal/studio/workspace"
)

type projectState struct {
	tree                           *projectTree
	current                        *workspace.Session
	inspect                        func(context.Context, string) (workspace.Root, error)
	check                          windowJob[folderResult]
	menu, trustPrompt, toolsPrompt bool
	pending                        workspace.Root
}

type folderResult struct {
	path   string
	root   workspace.Root
	err    error
	accept func(workspace.Root)
}

func (w *Workbench) chooseFolder() {
	if w.files.busy {
		return
	}
	options := app.OpenDirectoryOptions{Title: "Open Folder"}
	if s := w.folder.current; s != nil {
		options.InitialDirectory = s.Root().Path()
	}
	path, err := app.OpenDirectory(options)
	if errors.Is(err, app.ErrCanceled) {
		return
	}
	if err != nil {
		w.files.status = fmt.Sprintf("Folder picker: %v", err)
		return
	}
	w.OpenProject(path)
}

// OpenProject handles the native picker and a directory on the command line.
// Verify before asking about unsaved edits. Reopening the same directory must
// not reset the editor, permissions or tool lifetime.
func (w *Workbench) OpenProject(path string) {
	w.checkFolder(path, func(root workspace.Root) {
		if s := w.folder.current; s != nil && root.Same(s.Root()) {
			w.layout.ProjectHidden = false
			w.focusNext = editorPane
			w.visitProject(root.Path())
			w.files.status = "Already open: " + root.Path()
			return
		}
		if w.language.service != nil || w.debug.config != nil {
			w.folder.pending, w.folder.toolsPrompt = root, true
			return
		}
		w.confirmProject(root)
	})
}

// Use a private mailbox for each probe: even an uncancellable filesystem call
// returning after Cancel cannot complete a later Open Folder request.
func (w *Workbench) checkFolder(path string, accept func(workspace.Root)) {
	if w.files.busy || w.files.batch != nil || w.files.confirm || w.files.conflict || w.files.comparing {
		return
	}
	w.cancelOpen()
	w.DismissCompletion()
	w.files.busy = true
	inspect := w.folder.inspect
	startWindowJob(&w.folder.check, w.files.wake, func(ctx context.Context) folderResult {
		root, err := inspect(ctx, path)
		return folderResult{path: path, root: root, err: err, accept: accept}
	})
}

func (w *Workbench) cancelCheck() {
	if w.folder.check.done != nil {
		w.folder.check.stop()
		w.files.busy = false
	}
}

func (w *Workbench) wakeFolder() {
	if result, ok := w.folder.check.poll(); ok {
		w.files.busy = false
		if result.err != nil {
			for _, entry := range w.prefs.history.Projects {
				if entry.Path == result.path {
					if w.prefs.unavailable == nil {
						w.prefs.unavailable = make(map[string]bool)
					}
					w.prefs.unavailable[result.path] = true
					break
				}
			}
			w.files.status = fmt.Sprintf("Open folder failed: %v", result.err)
			return
		}
		result.accept(result.root)
	}
}

func (w *Workbench) confirmProject(root workspace.Root) {
	prompt := "Close project?"
	if root.Path() != "" {
		prompt = "Open folder “" + root.Name() + "”?"
	}
	// The directory can disappear or be replaced during a prompt or save.
	recheck := w.folder.toolsPrompt || w.saving()
	for _, e := range w.entries {
		recheck = recheck || e.doc.Dirty()
	}
	w.folder.toolsPrompt = false
	w.beginBatch(prompt, w.entries, func() {
		if recheck && root.Path() != "" {
			w.recheckRoot(root, func() { w.changeProject(root) })
			return
		}
		w.changeProject(root)
	})
}

func (w *Workbench) recheckRoot(root workspace.Root, apply func()) {
	w.checkFolder(root.Path(), func(now workspace.Root) {
		if !root.Same(now) {
			w.files.status = "Folder changed on disk. Select it again."
			return
		}
		apply()
	})
}

func (w *Workbench) closeProject() {
	if w.folder.current != nil {
		w.confirmProject(workspace.Root{})
	}
}

func (w *Workbench) changeProject(root workspace.Root) {
	w.flushBreakpointChanges(func() { w.installProject(root) })
}

// Detach callbacks on the window thread first. The worker owns the old
// resources while it joins them; no tool configuration crosses this boundary.
func (w *Workbench) installProject(root workspace.Root) {
	if w.detachBefore(func() { w.installProject(root) }) {
		return
	}
	w.debug.picker.job.stop()
	profile, wake, oldFile := w.prefs.profile, w.files.wake, w.bpDisk.file
	if w.discovery.cancel != nil {
		w.discovery.cancel()
	}
	w.discovery = toolDiscovery{}
	if w.folder.current != nil {
		w.explicit = nil
	}
	finish := w.finishSession(true)
	w.fileOp = operationDialog{}
	w.consoles = terminals{}
	w.search.stop()
	w.search = searchState{}
	w.finder = findBar{}
	w.stopWatch()
	w.folder.tree.stop()
	w.folder.tree = nil
	w.bpDisk = breakpointStorage{}
	old, service := w.folder.current, w.language.service
	w.unobserveSource()
	for _, e := range w.entries {
		w.closeSource(e)
	}
	w.stopDebug()
	debug := w.debug
	w.folder.current = nil
	w.debug, w.language = debugState{}, languageState{}
	w.watches = watchList{}
	w.points, w.bpView = BreakpointStore{}, breakpointPanel{}
	install := func() {
		w.layout.ProjectHidden = false
		if root.Path() == "" {
			w.resetDocuments(editor.NewScratch())
			w.files.status = "Project closed"
		} else {
			w.folder.current = workspace.New(root, false)
			w.folder.tree = newProjectTree(root, wake)
			w.resetDocuments(editor.NewUntitled())
			w.visitProject(root.Path())
			w.files.status = "Opened folder: " + root.Path()
		}
		w.applyPreferences()
	}
	if old == nil && service == nil && debug.cancel == nil && oldFile == nil && profile == "" {
		install()
		return
	}
	w.runFile("Changing workspace", func() fileResult {
		finish()
		oldFile.Close()
		if old != nil {
			old.Close()
		}
		debug.join()
		if service != nil {
			service.Close()
		}
		disk, points := openBreakpointStorage(profile, breakpointScope{root: root.Path()}, wake)
		session := loadSession(profile, root, wake)
		return fileResult{after: func() { w.bpDisk, w.points = disk, points; install(); w.restoreSession(session) }}
	})
}

func (w *Workbench) changeTrust(trusted bool) {
	old := w.folder.current
	if old == nil || w.files.busy || old.Trusted() == trusted {
		return
	}
	apply := func() {
		if w.detachBefore(func() { w.changeTrust(trusted) }) {
			return
		}
		w.debug.picker.job.stop()
		w.detachTools()
		w.stopDebug()
		debug := w.debug
		w.debug = debugState{}
		w.consoles = terminals{}
		w.folder.tree.stop()
		w.folder.tree = nil
		w.folder.current = nil
		w.runFile("Changing project trust", func() fileResult {
			debug.join()
			old.Close()
			return fileResult{after: func() {
				w.folder.current = workspace.New(old.Root(), trusted)
				w.folder.tree = newProjectTree(old.Root(), w.files.wake)
				w.files.status = "Project permissions updated"
			}}
		})
	}
	if trusted {
		w.recheckRoot(old.Root(), apply)
	} else {
		apply()
	}
}

// ShutdownProject is called after the window loop, including abnormal exit.
func (w *Workbench) ShutdownProject() {
	w.structure.job.stop()
	w.search.stop()
	if w.discovery.cancel != nil {
		w.discovery.cancel()
		w.CloseDebugger()
		if w.language.service != nil {
			w.language.service.Close()
		}
	}
	w.finishSession(false)()
	w.stopWatch()
	w.folder.tree.stop()
	w.bpDisk.file.Close()
	w.cancelCheck()
	if s := w.folder.current; s != nil {
		s.Close()
		w.folder.current = nil
	}
}
