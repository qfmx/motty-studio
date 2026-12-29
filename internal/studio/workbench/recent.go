package workbench

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/settings"
	"motty/internal/studio/workspace"
	"motty/internal/workbench/icons"
)

func (w *Workbench) saveHistory(history settings.History) {
	for path := range w.prefs.unavailable {
		if !slices.ContainsFunc(history.Projects, func(entry settings.Project) bool { return entry.Path == path }) {
			delete(w.prefs.unavailable, path)
		}
	}
	w.prefs.history = history
	w.prefs.historyFile.Save(history)
}

// Only called after validation, any save prompts and resource cleanup.
func (w *Workbench) visitProject(path string) {
	delete(w.prefs.unavailable, path)
	w.saveHistory(w.prefs.history.Visit(path))
}

func (w *Workbench) locateProject(old string) {
	path, err := app.OpenDirectory(app.OpenDirectoryOptions{Title: "Locate Project"})
	if errors.Is(err, app.ErrCanceled) {
		return
	}
	if err != nil {
		w.files.status = fmt.Sprintf("Folder picker: %v", err)
		return
	}
	w.prefs.recentOpen = false
	w.checkFolder(path, func(root workspace.Root) {
		w.saveHistory(w.prefs.history.Relocate(old, root.Path()))
		delete(w.prefs.unavailable, old)
		delete(w.prefs.unavailable, root.Path())
		w.prefs.recentOpen = true
		w.files.status = "Updated project location: " + root.Path()
	})
}

func (w *Workbench) recentList(manage bool) {
	p := &w.prefs
	for _, pinned := range []bool{true, false} {
		first := true
		for _, entry := range p.history.Projects {
			if entry.Pinned != pinned {
				continue
			}
			if first {
				title := "Recent"
				if pinned {
					title = "Pinned"
				}
				ui.Text(title).FontSize(12).Bold().MarginTop(6)
				first = false
			}
			path := entry.Path
			ui.Key(path)
			ui.Column().FillWidth().Children(func() {
				ui.Row().Gap(5).Height(30).Items(ui.Center).Children(func() {
					name := filepath.Base(path)
					if p.unavailable[path] {
						name += " · Unavailable"
					}
					if ui.Button(name).Icon(icons.FolderSolid).Small().TextStart().Ghost().Grow(1).Tooltip(path).Disabled(w.files.busy).Clicked() {
						p.recentOpen = false
						ui.After(func() { w.OpenProject(path) })
					}
					if !manage {
						return
					}
					label := "Pin"
					if entry.Pinned {
						label = "Unpin"
					}
					if ui.Button(label).Small().Outline().Clicked() {
						ui.After(func() { w.saveHistory(p.history.Pin(path, !entry.Pinned)) })
					}
					if ui.Button("Locate…").Small().Ghost().Clicked() {
						ui.After(func() { w.locateProject(path) })
					}
					if ui.Button("Remove").Small().Ghost().Clicked() {
						ui.After(func() { w.saveHistory(p.history.Remove(path)) })
					}
				})
				ui.Text(path).FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
			})
		}
	}
}

func (w *Workbench) recentDialog() {
	p := &w.prefs
	ui.Modal(&p.recentOpen, "Recent Projects", ui.ModalSpec{Width: 650}, func() {
		if err := p.historyFile.Err(); err != nil {
			ui.Text(err.Error()).FontSize(12).Ellipsis().EllipsisTooltip(true)
		}
		if p.clearRecent {
			ui.Paragraph("Clear unpinned projects from this list? Pinned entries, project files and settings will be kept.", 3)
			return
		}
		if len(p.history.Projects) == 0 {
			ui.Text("Open a folder to add a project here.").Muted()
			return
		}
		ui.Scroll().Height(min(360, ui.PageBounds().Height-180)).FillWidth().Children(func() {
			ui.Column().FillWidth().PadX(4).Children(func() { w.recentList(true) })
		})
	}, func() {
		if p.clearRecent {
			if ui.Button("Cancel").Outline().Clicked() {
				p.clearRecent = false
			}
			if ui.Button("Clear Unpinned").Danger().Clicked() {
				p.clearRecent = false
				ui.After(func() { w.saveHistory(p.history.ClearRecent()) })
			}
			return
		}
		hasRecent := slices.ContainsFunc(p.history.Projects, func(entry settings.Project) bool { return !entry.Pinned })
		if ui.Button("Clear Recent…").Ghost().Disabled(!hasRecent).Clicked() {
			p.clearRecent = true
		}
		if ui.Button("Done").Clicked() {
			p.recentOpen = false
		}
	})
}
