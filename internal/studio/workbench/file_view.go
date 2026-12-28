package workbench

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"
)

func (w *Workbench) fileButtons() {
	busy := w.files.busy
	if ui.Button("New").Small().Ghost().Tooltip(chordLabel('n')).Disabled(busy).Clicked() {
		ui.After(w.newDocument)
	}
	if ui.Button("Open").Small().Ghost().Tooltip(chordLabel('o')).Disabled(busy).Clicked() {
		ui.After(w.chooseOpen)
	}
	if ui.Button("Save").Small().Ghost().Tooltip(chordLabel('s')).Disabled(busy).Clicked() {
		ui.After(func() { w.save(false, nil) })
	}
	if ui.Button("Save As").Small().Ghost().Disabled(busy).Clicked() {
		ui.After(func() { w.save(true, nil) })
	}
}

func (w *Workbench) fileShortcuts() {
	if ui.Shortcut(ui.Primary, "n") && !w.files.busy {
		ui.After(w.newDocument)
	}
	if ui.Shortcut(ui.Primary, "o") && !w.files.busy {
		ui.After(w.chooseOpen)
	}
	if ui.Shortcut(ui.Primary, "s") && !w.files.busy {
		ui.After(func() { w.save(false, nil) })
	}
	if ui.Shortcut(ui.Primary|ui.Shift, "s") && !w.files.busy {
		ui.After(func() { w.save(true, nil) })
	}
}

func (w *Workbench) documentDialogs() {
	if ui.Modal(&w.files.confirm, w.files.prompt, ui.ModalSpec{
		Description: "Your edits to " + w.doc.Name() + " are not saved.",
	}, nil, func() {
		if ui.Button("Cancel").Outline().Clicked() {
			w.files.confirm = false
		}
		if ui.Button("Discard").Danger().Clicked() {
			w.files.confirm = false
			ui.After(w.files.pending)
		}
		if ui.Button("Save and Continue").Clicked() {
			w.files.confirm = false
			next := w.files.pending
			ui.After(func() { w.save(false, next) })
		}
	}) || !w.files.confirm {
		w.files.pending = nil
	}

	ui.Modal(&w.files.conflict, "File changed on disk", ui.ModalSpec{
		Width: 610, Description: "Studio did not overwrite the file. Keep editing, compare both versions, reload the disk copy, or save to a new file.",
	}, nil, func() {
		if ui.Button("Keep Editing").Outline().Clicked() {
			w.files.conflict = false
		}
		if ui.Button("Compare").Outline().Clicked() {
			w.files.conflict = false
			ui.After(w.compareDisk)
		}
		if ui.Button("Reload").Danger().Clicked() {
			w.files.conflict = false
			ui.After(func() {
				w.replaceEditor("Reload from disk?", func() { w.openPath(w.doc.Path()) })
			})
		}
		if ui.Button("Save Copy").Clicked() {
			w.files.conflict = false
			ui.After(func() { w.save(true, nil) })
		}
	})

	if w.files.comparing && w.files.diff != nil {
		ui.Modal(&w.files.comparing, "Disk vs. unsaved text", ui.ModalSpec{
			Width: 900, Description: "Left: current disk file. Right: unsaved editor text. Comparison does not change either version.",
		}, func() {
			box := codeeditor.DiffView("Document comparison", w.files.diff).Height(min(300, ui.PageBounds().Height-155)).FillWidth()
			box.HitWith(box.N().ID, "Document comparison", gfx.HitOptions{Role: gfx.RoleGroup, Presentational: true})
		}, func() {
			if ui.Button("Done").Outline().Clicked() {
				w.files.comparing = false
			}
		})
	}
	if !w.files.comparing {
		w.files.diff = nil
	}
}
