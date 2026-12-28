package workbench

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/editor"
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

// Workbench lives on the window thread and hosts one active local document.
// Project trees and tool sessions will attach to its panes later.
type Workbench struct {
	layout    Layout
	project   ui.SplitterState
	main      ui.SplitterState
	active    tool
	doc       *editor.Editor
	docID     int
	files     fileState
	language  languageState
	debug     debugState
	focusNext pane
}

func New(layout Layout, wake func()) *Workbench {
	if !layout.Valid() {
		layout = DefaultLayout()
	}
	return &Workbench{
		layout:    layout,
		project:   ui.SplitterState{Ratio: layout.ProjectRatio},
		main:      ui.SplitterState{Ratio: layout.MainRatio},
		active:    toolWithID(layout.ActiveTool),
		doc:       editor.NewScratch(),
		files:     fileState{done: make(chan fileResult, 1), wake: wake},
		focusNext: editorPane,
	}
}

// DismissCompletion is also used when the native window loses the keyboard.
func (w *Workbench) DismissCompletion() gfx.EventResult {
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
	w.shortcuts()
	w.fileShortcuts()
	w.debugShortcuts()
	ui.Column().Fill().Children(func() {
		w.toolbar()
		ui.Key("workspace")
		ui.Column().Grow(1).Children(func() {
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
				w.editorView()
			})
			if !w.layout.ToolsHidden {
				ui.Splitter(&w.main).Mins(mainMinHeight, toolsMinHeight).Label("Resize tool window")
				w.toolsView()
			}
		})
		w.statusBar()
	})
	w.documentDialogs()
}

func (w *Workbench) shortcuts() {
	if ui.Shortcut(ui.Primary, "1") {
		w.layout.ProjectHidden = false
		w.focusNext = projectPane
	}
	if ui.Shortcut(ui.Primary, "2") {
		w.focusNext = editorPane
	}
	if ui.Shortcut(ui.Primary, "3") {
		w.layout.ToolsHidden = false
		w.focusNext = toolsPane
	}
	if ui.Shortcut(ui.Primary, "b") {
		w.toggleProject()
	}
	if ui.Shortcut(ui.Primary, "j") {
		w.toggleTools()
	}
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
