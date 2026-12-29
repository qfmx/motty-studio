package workbench

import (
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
	"motty/internal/studio/settings"
	"motty/internal/studio/workspace"
)

const (
	MinWidth  = 680
	MinHeight = 440

	projectMinWidth = 172
	projectMaxWidth = 420
	editorMinWidth  = 320
	mainMinHeight   = 180
	toolsMinHeight  = 116
)

type pane uint8

const (
	projectPane pane = iota + 1
	editorPane
	toolsPane
)

type tool struct{ id, label, message string }

var tools = []tool{
	{"run", "Run", "No run session."},
	{"debug", "Debug", "For Go debugging, launch Studio with -dlv and -debug-dir."},
	{"terminal", "Terminal", "No terminal session."},
	{"problems", "Problems", "No diagnostics to display."},
	{"build", "Build", "No build output."},
	{"git", "Git", "No repository open."},
	{"services", "Services", "No services connected."},
}

func toolWithID(id string) tool {
	for _, t := range tools {
		if t.id == id {
			return t
		}
	}
	return tool{}
}

// Workbench owns the document registry and the focused editor on the window thread.
type Workbench struct {
	menus       menuState
	structure   structureState
	explicit    settings.Values
	discovery   toolDiscovery
	consoles    terminals
	finder      findBar
	search      searchState
	monitoring  bool
	cleanExit   bool
	sessionFile *settings.File[sessionLayout]
	drafts      *draftStore
	groups      *editorGroups
	watch       diskWatch
	fileOp      operationDialog
	layout      Layout
	project     ui.SplitterState
	main        ui.SplitterState
	active      tool
	problemList ui.ListState
	documentTable
	files     fileState
	folder    projectState
	prefs     preferences
	language  languageState
	debug     debugState
	watches   watchList
	points    BreakpointStore
	bpView    breakpointPanel
	bpDisk    breakpointStorage
	focusNext pane
}

func New(layout Layout, wake func()) *Workbench {
	if !layout.Valid() {
		layout = DefaultLayout()
	}
	w := &Workbench{
		layout:        layout,
		project:       ui.SplitterState{Ratio: layout.ProjectRatio},
		main:          ui.SplitterState{Ratio: layout.MainRatio},
		active:        toolWithID(layout.ActiveTool),
		documentTable: documentTable{read: document.Open},
		folder:        projectState{inspect: workspace.Inspect},
		files:         fileState{write: document.Draft.Save, done: make(chan fileResult, 1), wake: wake},
		focusNext:     editorPane,
	}
	w.resetDocuments(editor.NewScratch())
	w.applyPreferences()
	return w
}

// DismissCompletion is also used when the native window loses the keyboard.
func (w *Workbench) DismissCompletion() gfx.EventResult {
	w.watch.due = time.Time{}
	w.language.definition.stop()
	return gfx.EventResult{Repaint: w.doc.DismissCompletion()}
}

// Layout returns a snapshot. Saving it belongs to the app lifecycle, not paint.
func (w *Workbench) Layout() Layout {
	layout := w.layout
	layout.ProjectRatio = w.project.Ratio
	layout.MainRatio = w.main.Ratio
	layout.ActiveTool = w.active.id
	return layout
}

func (w *Workbench) View() {
	w.updateStructure()
	w.snapshotDrafts(time.Now())
	if w.monitoring {
		w.watchDisk()
	}
	w.shortcuts()
	if !w.terminalFocused() {
		w.debugShortcuts()
	}
	ui.Column().Fill().Background(ui.PageTheme().Muted).Children(func() {
		w.toolbar()
		w.findView()
		ui.Row().Grow(1).Basis(0).MinHeight(0).Children(func() {
			w.leftRail()
			ui.Key("workspace")
			ui.Column().Grow(1).Basis(0).MinWidth(0).Children(func() {
				ui.Key("upper")
				upper := ui.Row()
				if w.layout.ToolsHidden {
					upper.Grow(1)
				} else {
					upper.Height(w.main.Pos)
				}
				upper.Children(func() {
					if !w.layout.ProjectHidden {
						w.projectView()
						ui.Splitter(&w.project).Mins(projectMinWidth, editorMinWidth).
							Maxs(projectMaxWidth, 0).Label("Resize project panel")
					}
					ui.Row().Grow(1).Basis(0).MinWidth(0).Children(func() {
						ui.Row().Grow(1).Basis(0).MinWidth(0).Clip().Radius(8).Background(ui.PageTheme().Background).Children(w.editorView)
						if id := w.inspectorID(); id != "" {
							w.inspectorView(id)
						}
					})
				})
				if !w.layout.ToolsHidden {
					// While debugging, reserve the control strip, scope header and at
					// least two variable rows. Don't overwrite the normal split ratio.
					minimum := float32(toolsMinHeight)
					if w.active.id == "debug" && w.debug.config != nil {
						minimum = 178
					}
					ui.Splitter(&w.main).Mins(mainMinHeight, minimum).Label("Resize tool window")
					w.toolsView()
				}
			})
			w.rightRail()
		})
		w.statusBar()
	})
	w.operationView()
	w.searchView()
	w.recoveryView()
	w.documentDialogs()
	w.folderDialogs()
	w.preferenceDialogs()
	w.breakpointDialogs()
	w.expressionDialogs()
	w.attachDialogs()
}

func (w *Workbench) toggleProject() {
	w.layout.ProjectHidden = !w.layout.ProjectHidden
	w.focusNext = editorPane
	if !w.layout.ProjectHidden {
		w.focusNext = projectPane
	}
}

func (w *Workbench) toggleTools() {
	w.layout.ToolsHidden = !w.layout.ToolsHidden
	w.focusNext = editorPane
	if !w.layout.ToolsHidden {
		w.focusNext = toolsPane
	}
}

func (w *Workbench) panel(key, label string, target pane) ui.Box {
	ui.Key(key)
	id := ui.ID()
	box := ui.Column().HitWith(id, label, gfx.HitOptions{Role: gfx.RoleGroup}).
		Border(1, gfx.Color{}).Focused(ui.Look{}.Border(ui.PageTheme().Ring))
	if w.focusNext == target {
		box.RequestFocus()
		w.focusNext = 0
	}
	return box
}
