package workbench

import (
	"fmt"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

func (w *Workbench) toolbar() {
	ui.Row().Height(52).PadX(16).Gap(10).Items(ui.Center).Background(ui.PageTheme().Card).Children(func() {
		w.fileMenu()
		w.fileButtons()
		if ui.PageBounds().Width >= 800 && ui.Button("Settings").Small().Ghost().Tooltip(w.commandLabel("settings")).Disabled(w.files.busy).Clicked() {
			w.command("settings")
		}
		ui.Spacer().Grow(1)
		projectLabel := "Hide Project"
		if w.layout.ProjectHidden {
			projectLabel = "Show Project"
		}
		if ui.Button(projectLabel).Small().Outline().Tooltip(w.commandLabel("toggleProject")).Clicked() {
			w.command("toggleProject")
		}
		toolsLabel := "Hide Tools"
		if w.layout.ToolsHidden {
			toolsLabel = "Show Tools"
		}
		if ui.Button(toolsLabel).Small().Outline().Tooltip(w.commandLabel("toggleTools")).Clicked() {
			w.command("toggleTools")
		}
	})
	line()
}

func (w *Workbench) projectView() {
	if w.focusNext == projectPane && w.folder.tree != nil {
		w.focusNext = 0
		w.folder.tree.focus = true
	}
	w.panel("project", "Project panel", projectPane).Width(w.project.Pos).Shrink(0).
		Background(ui.PageTheme().Card).Children(func() {
		if w.folder.tree != nil {
			w.projectFiles()
			return
		}
		paneHeading("Project")
		ui.Scroll().Grow(1).FillWidth().Children(func() {
			ui.Column().FillWidth().Pad(14).Gap(7).Children(w.folderPanel)
		})
	})
}

func (w *Workbench) editorView() {
	if w.groups != nil {
		w.splitView()
		return
	}
	ui.Key("editor")
	id := ui.ID()
	ui.Column().Grow(1).Basis(0).MinWidth(0).HitWith(id, "Editor area", gfx.HitOptions{Role: gfx.RoleGroup, SkipFocus: true}).Children(func() {
		w.tabBar()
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
		if w.active.id == "terminal" {
			w.terminalView()
			return
		}
		if w.active.id == "debug" && w.bpView.visible {
			w.breakpointsView()
			return
		}
		if w.active.id == "debug" && w.debug.config != nil {
			w.debugView()
			return
		}
		ui.Column().Grow(1).Pad(16).Children(func() {
			if w.active.id == "problems" {
				w.problemsView()
				return
			}
			if w.active.id == "services" && w.folder.current != nil {
				ui.Row().Gap(8).Children(func() {
					if ui.Button("Go Settings").Small().Clicked() {
						ui.After(func() { w.openSettings(); w.prefs.dialog.query = "go tools" })
					}
					if ui.Button("Detect & restart").Small().Disabled(!w.folder.current.Trusted() || w.debug.cancel != nil).Clicked() {
						ui.After(w.detectTools)
					}
					ui.Text(w.discovery.notice).FontSize(12)
				})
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
		w.breakpointsButton()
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
	focusHint := w.commandLabel("focusProject") + " / " + w.commandLabel("focusEditor") + " / " + w.commandLabel("focusTools")
	line()
	ui.Row().Height(28).PadX(14).Items(ui.Center).Background(ui.PageTheme().Card).Children(func() {
		status := w.files.status
		if w.folder.check.done != nil {
			status = "Checking folder…"
			if ui.Button("Cancel Check").XSmall().Ghost().Clicked() {
				ui.After(w.cancelCheck)
			}
		}
		if s := w.folder.current; s != nil {
			mode := "Restricted"
			if s.Trusted() {
				mode = "Trusted"
			}
			ui.Text(mode + " · " + s.Root().Name()).FontSize(11).Bold().Ellipsis().EllipsisTooltip(true)
		} else if status == "" {
			status = "No active project"
		}
		if w.language.service != nil {
			info := w.language.service.Status()
			label := fmt.Sprintf("LSP: %d Go files", info.Documents)
			paused := 0
			for _, e := range w.entries {
				if e.analysis.paused {
					paused++
				}
			}
			if paused > 0 {
				label += fmt.Sprintf(" · %d paused (>4 MiB)", paused)
			}
			if info.Phase == "Failed" {
				label = "LSP: failed — see Services"
			}
			ui.Text(label).FontSize(11).Muted()
		}
		ui.Text(status).Grow(1).FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
		if w.drafts != nil && w.drafts.warning != "" {
			ui.Text("Draft warning: " + w.drafts.warning).FontSize(11).Ellipsis().EllipsisTooltip(true)
		} else if err := w.bpDisk.err(); err != nil {
			if ui.Button("Breakpoint warning").XSmall().Ghost().Tooltip(err.Error()).Clicked() {
				w.active, w.layout.ToolsHidden, w.bpView.visible = toolWithID("debug"), false, true
			}
		} else if err := w.prefs.configFile.Err(); err != nil {
			if ui.Button("Settings warning").XSmall().Ghost().Tooltip(err.Error()).Clicked() {
				w.command("settings")
			}
		} else if err := w.prefs.historyFile.Err(); err != nil {
			if ui.Button("History warning").XSmall().Ghost().Tooltip(err.Error()).Clicked() {
				w.command("recent")
			}
		} else {
			ui.Text("Focus: " + focusHint).FontSize(11).Muted()
		}
	})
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
