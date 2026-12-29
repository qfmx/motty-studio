package workbench

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/editor"
	"motty/internal/workbench/icons"
)

func (w *Workbench) projectView() {
	if w.focusNext == projectPane && w.folder.tree != nil {
		w.focusNext = 0
		w.folder.tree.focus = true
	}
	w.panel("project", "Project panel", projectPane).Width(w.project.Pos).Shrink(0).Radius(8).Clip().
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

func (w *Workbench) editorSource(doc *editor.Editor, focus, busy bool) {
	doc.EmptyHints = doc.EmptyHints[:0]
	if doc.Path() == "" && doc.Text() == "" && w.folder.current != nil {
		doc.EmptyHints = append(doc.EmptyHints, editor.EmptyHint{Action: "Quick Open", Keys: w.commandLabel("quick")}, editor.EmptyHint{Action: "Project Search", Keys: w.commandLabel("search")}, editor.EmptyHint{Action: "Search Commands", Keys: w.commandLabel("commands")}, editor.EmptyHint{Action: "Terminal", Keys: "Alt+F12"})
	}
	doc.Source(focus, busy)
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
		ui.Column().Grow(1).Children(func() { w.editorSource(w.doc, focus, w.files.busy) })
	})
}

func (w *Workbench) toolsView() {
	w.panel("tools", "Tool window", toolsPane).Grow(1).Radius(8).Clip().
		Background(ui.PageTheme().Card).Children(func() {
		ui.Row().Height(35).PadX(10).Gap(6).Items(ui.Center).Children(func() {
			ui.Tabs(&w.active, tools, func(t tool) string { return t.label }).Fit().Line().FontSize(12).TabIcons(func(i int) gfx.Icon { return toolGlyph(tools[i].id) })
			ui.Spacer().Grow(1)
			if toolIconButton("Minimize tool window", icons.Minus, false) {
				w.toggleTools()
			}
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
						w.openGoSettings()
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
			if w.active.id == "run" || w.active.id == "build" || w.active.id == "git" {
				w.idleTool()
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
	t := ui.PageTheme()
	ui.Row().Height(28).PadX(12).Gap(9).Items(ui.Center).Background(t.Muted).Children(func() {
		status := w.files.status
		if strings.HasPrefix(status, "Opened ") || strings.HasPrefix(status, "Opened folder:") {
			status = ""
		}
		if w.folder.check.done != nil {
			status = "Checking folder…"
			if ui.Button("Cancel Check").XSmall().Ghost().Clicked() {
				ui.After(w.cancelCheck)
			}
		}
		if s := w.folder.current; s != nil {
			ui.Icon(icons.FolderSolid).Size(14, 14).Color(t.MutedForeground)
			ui.Text(s.Root().Name()).MaxWidth(180).FontSize(12).Ellipsis().EllipsisTooltip(true)
			if !s.Trusted() {
				ui.Icon(icons.Lock).Size(12, 12).Color(t.MutedForeground)
			}
			if w.doc.Path() != "" {
				ui.Icon(icons.ChevronRight).Size(13, 13).Color(t.MutedForeground)
				name := w.doc.Name()
				if rel, ok := under(s.Root().Path(), w.doc.Path()); ok {
					name = strings.ReplaceAll(filepath.ToSlash(rel), "/", "  ›  ")
				}
				icon, ink := fileGlyph(name)
				ui.Icon(icon).Size(16, 16).Color(ink)
				ui.Text(name).FontSize(12).MaxWidth(ui.PageBounds().Width * .24).Ellipsis().EllipsisTooltip(true)
			}
		} else {
			ui.Icon(icons.CodeXml).Size(15, 15).Color(accent())
			ui.Text(w.doc.Name()).MaxWidth(165).FontSize(12).Ellipsis().EllipsisTooltip(true)
		}
		if w.doc.Base().ReadOnly() {
			ui.Text("Read-only").FontSize(11).Muted()
		}
		if w.doc.Large() {
			ui.Text("Large file · analysis paused").FontSize(11).Muted().MinWidth(0).Ellipsis()
		}
		if w.language.service != nil && ui.PageBounds().Width > 860 {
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
		ui.Text(status).Grow(1).Basis(0).MinWidth(0).FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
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
			row, col := w.doc.Coordinates()
			encoding, ending := w.doc.Encoding()
			ui.Text(fmt.Sprintf("%d:%d", row, col)).FontSize(12).Color(t.Foreground)
			ui.Text(ending).FontSize(12).Muted()
			ui.Text(encoding).FontSize(12).Muted()
			if ui.PageBounds().Width > 780 {
				label := "Spaces: "
				if w.doc.IsGo() {
					label = "Tab size: "
				}
				ui.Text(label + w.prefs.effective["tabWidth"]).FontSize(12).Muted()
			}
			if w.doc.IsGo() {
				ui.Icon(icons.MitGo).Size(18, 18).Color(gfx.RGB24(0x27b6d5))
			}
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

func (w *Workbench) idleTool() {
	t := ui.PageTheme()
	id := w.active.id
	title := "No active run"
	help := "Open a terminal to run a command or start a debug session."
	if id == "build" {
		title = "No build output"
		help = "Use a project terminal to build your package."
	}
	if id == "git" {
		title = "Git"
		help = "Use a project terminal to inspect repository changes."
	}
	ui.Row().Grow(1).Gap(14).Center().Children(func() {
		ui.Icon(toolGlyph(id)).Size(25, 25).Color(t.MutedForeground)
		ui.Column().Gap(5).MaxWidth(345).Children(func() {
			ui.Text(title).FontSize(13).Bold()
			if ui.PageBounds().Height > 530 {
				ui.Text(help).FontSize(12).Muted()
			}
		})
		if w.folder.current == nil {
			if ui.Button("Open a project").Small().Icon(icons.FolderOpen).Outline().Disabled(w.files.busy).Clicked() {
				w.command("openFolder")
			}
		} else if ui.Button("Open terminal").Small().Icon(icons.SquareTerminal).Outline().Clicked() {
			w.showTerminal()
		}
	})
}
