package workbench

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"
)

func (w *Workbench) fileButtons() {
	busy := w.files.busy
	if ui.Button("New").Small().Ghost().Tooltip(w.commandLabel("new")).Disabled(busy).Clicked() {
		w.command("new")
	}
	if ui.Button("Open").Small().Ghost().Tooltip(w.commandLabel("open")).Disabled(busy).Clicked() {
		w.command("open")
	}
	if ui.Button("Save").Small().Ghost().Tooltip(w.commandLabel("save")).Disabled(busy).Clicked() {
		w.command("save")
	}
	if ui.Button("Save As").Small().Ghost().Tooltip(w.commandLabel("saveAs")).Disabled(busy).Clicked() {
		w.command("saveAs")
	}
}

func (w *Workbench) documentDialogs() {
	if b := w.files.batch; w.files.confirm && b != nil {
		e := b.items[b.asked].entry
		decided := false
		ui.Modal(&w.files.confirm, w.files.prompt, ui.ModalSpec{Description: "Your edits to " + e.label() + " are not saved."}, nil, func() {
			if ui.Button("Cancel").Outline().Clicked() {
				w.files.confirm = false
			}
			discard := ui.Button("Discard").Danger().Clicked()
			save := ui.Button("Save and Continue").Clicked()
			if discard || save {
				decided = true
				w.files.confirm = false
				ui.After(func() { w.decide(save) })
			}
		})
		if !w.files.confirm && !decided {
			w.abortBatch("Canceled")
		}
	}
	if len(w.files.conflicts) > 0 && !w.files.busy && !w.files.comparing && w.files.batch == nil {
		e := w.files.conflicts[0]
		w.files.conflict = true
		ui.Modal(&w.files.conflict, "File changed on disk", ui.ModalSpec{
			Width: 610, Description: "Studio did not overwrite " + e.label() + ". Keep editing, compare both versions, reload the disk copy, or save to a new file.",
		}, nil, func() {
			if ui.Button("Keep Editing").Outline().Clicked() {
				w.files.conflict = false
			}
			if ui.Button("Compare").Outline().Clicked() {
				w.files.conflict = false
				ui.After(func() { w.compareDisk(e) })
			}
			if ui.Button("Reload").Danger().Clicked() {
				w.files.conflict = false
				ui.After(func() { w.reload(e) })
			}
			if ui.Button("Save Copy").Clicked() {
				w.files.conflict = false
				ui.After(func() { w.save(e, true) })
			}
		})
		if !w.files.conflict {
			w.files.conflicts[0] = nil
			w.files.conflicts = w.files.conflicts[1:]
		}
	}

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
