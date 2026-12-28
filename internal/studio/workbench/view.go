package workbench

import (
	"fmt"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/keymap"
	"github.com/vivaui/viva/ui"
)

func (w *Workbench) toolbar() {
	ui.Row().Height(52).PadX(16).Gap(10).Items(ui.Center).Background(ui.PageTheme().Card).Children(func() {
		ui.Text("Workspace").FontSize(15).Bold()
		w.fileButtons()
		ui.Spacer().Grow(1)
		projectLabel := "Hide Project"
		if w.layout.ProjectHidden {
			projectLabel = "Show Project"
		}
		if ui.Button(projectLabel).Small().Outline().Tooltip(chordLabel('b')).Clicked() {
			w.toggleProject()
		}
		toolsLabel := "Hide Tools"
		if w.layout.ToolsHidden {
			toolsLabel = "Show Tools"
		}
		if ui.Button(toolsLabel).Small().Outline().Tooltip(chordLabel('j')).Clicked() {
			w.toggleTools()
		}
	})
	line()
}

func (w *Workbench) projectView() {
	w.panel("project", "Project panel", projectPane).Width(w.project.Pos).
		Background(ui.PageTheme().Card).Children(func() {
		paneHeading("Project")
		ui.Column().Pad(16).Gap(6).Children(func() {
			ui.Text("No project open").FontSize(13).Bold()
			ui.Paragraph("The project tree will appear here.", 3).FontSize(12).Muted()
		})
	})
}

func (w *Workbench) editorView() {
	ui.Key("editor")
	id := ui.ID()
	ui.Column().Grow(1).HitWith(id, "Editor area", gfx.HitOptions{Role: gfx.RoleGroup, SkipFocus: true}).Children(func() {
		focus := w.focusNext == editorPane
		if focus {
			w.focusNext = 0
		}
		ui.KeyInt(w.docID)
		ui.Column().Grow(1).Children(func() { w.doc.View(focus, w.files.busy) })
	})
}

func (w *Workbench) toolsView() {
	w.panel("tools", "Tool window", toolsPane).Grow(1).
		Background(ui.PageTheme().Card).Children(func() {
		ui.Row().Height(40).PadX(14).Items(ui.Center).Children(func() {
			ui.Tabs(&w.active, tools, func(t tool) string { return t.label }).Fit().Line().FontSize(12)
		})
		line()
		if w.active.id == "debug" && w.debug.config != nil {
			w.debugView()
			return
		}
		ui.Column().Grow(1).Pad(16).Children(func() {
			if w.active.id == "problems" {
				w.problemsView()
				return
			}
			if w.active.id == "services" && w.language.service != nil {
				status := w.language.service.Status()
				ui.Text(fmt.Sprintf("LSP: %s (restarts: %d)", status.Phase, status.Restarts)).FontSize(13)
				if status.Failure != "" {
					ui.Text(status.Failure).FontSize(12).Muted().Ellipsis()
				}
				return
			}
			ui.Text(w.active.message).FontSize(13).Muted()
			if w.active.id == "debug" {
				w.debugPreview()
			}
		})
	})
}

// Without an opted-in debugger the preview never starts a process.
func (w *Workbench) debugPreview() {
	line := w.doc.ExecutionLine()
	ui.Row().Height(32).Gap(8).Items(ui.Center).Children(func() {
		if ui.Button("Preview execution line").Small().Outline().Disabled(w.files.busy).Clicked() {
			ui.After(w.doc.PreviewExecutionLine)
		}
		if ui.Button("Clear preview").Small().Ghost().Disabled(line == 0 || w.files.busy).Clicked() {
			ui.After(func() { w.doc.SetExecutionLine(0) })
		}
		if line != 0 {
			ui.Text(fmt.Sprintf("Preview: %s:%d", w.doc.Name(), line)).FontSize(12).Muted().Ellipsis()
		}
	})
}

func (w *Workbench) statusBar() {
	focusHint := chordLabel('1')
	line()
	ui.Row().Height(28).PadX(14).Items(ui.Center).Background(ui.PageTheme().Card).Children(func() {
		status := w.files.status
		if status == "" {
			status = "No active project"
		}
		ui.Text(status).Grow(1).FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
		ui.Text("Focus: " + focusHint + " / 2 / 3").FontSize(11).Muted()
	})
}

func chordLabel(key byte) string {
	return (keymap.Chord{Modifiers: ui.Primary, Char: key}).Label()
}

func paneHeading(label string) {
	ui.Row().Height(36).PadX(16).Items(ui.Center).Background(ui.PageTheme().Card).Children(func() {
		ui.Text(label).FontSize(13).Bold()
	})
	line()
}

func line() {
	ui.Row().Height(1).Background(ui.PageTheme().Border)
}
