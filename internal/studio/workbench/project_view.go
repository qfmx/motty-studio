package workbench

import (
	"path/filepath"

	"github.com/vivaui/viva/ui"
)

func (w *Workbench) fileMenu() {
	button := ui.Button("File").Small().Outline().Disabled(w.files.busy)
	if button.Clicked() {
		w.folder.menu = !w.folder.menu
	}
	ui.Menu(button, &w.folder.menu, func(items *ui.MenuItems) {
		items.WidthRange(260, 260)
		item := func(id, label string) {
			action := items.Item(label).Disabled(!w.commandEnabled(id))
			if chord, ok := w.prefs.bindings[id]; ok {
				action = action.Keys(chord.Modifiers, chord.name)
			}
			if action.Clicked() {
				w.command(id)
			}
		}
		item("openFolder", "Open Folder…")
		item("recent", "Recent Projects…")
		item("closeProject", "Close Project")
		items.Separator()
		item("new", "New File")
		item("open", "Open File…")
		item("save", "Save File")
		item("saveAs", "Save File As…")
		item("saveAll", "Save All")
		item("closeFile", "Close File")
		item("closeAll", "Close All")
		items.Separator()
		item("settings", "Settings…")
		item("commands", "Search Commands…")
	})
}

func (w *Workbench) documentList() {
	line()
	ui.Text("Open Documents").FontSize(12).Bold()
	if w.language.service != nil {
		ui.Text("LSP: active file only").FontSize(11).Muted()
	}
	for _, e := range w.entries {
		ui.KeyInt(e.docID)
		name := e.doc.Name()
		if e.doc.Path() == "" {
			name = e.label()
		} else {
			name += " · " + filepath.Base(filepath.Dir(e.doc.Path()))
		}
		if e.doc.Dirty() {
			name = "* " + name
		}
		if e.writes.done != nil {
			name = "Saving · " + name
		}
		tip := e.label()
		if e.writes.failure != nil {
			name = "Save failed · " + name
			tip += " — " + e.writes.failure.Error()
		}
		button := ui.Button(name).Small().FillWidth().Tooltip(tip).Disabled(w.files.busy || w.files.batch != nil)
		if e == w.openDocument {
			button.Outline()
		} else {
			button.Ghost()
		}
		if button.Clicked() {
			ui.After(func() { w.selectDocument(e) })
		}
	}
}

func (w *Workbench) folderPanel() {
	s := w.folder.current
	busy := w.files.busy
	if s == nil {
		ui.Text("No project open").FontSize(13).Bold()
		ui.Paragraph("Open a local folder to start a project in restricted mode.", 4).FontSize(12).Muted()
		if ui.Button("Open Folder").Small().FillWidth().Disabled(busy).Clicked() {
			w.command("openFolder")
		}
		w.documentList()
		if len(w.prefs.history.Projects) > 0 {
			if ui.Button("Manage Recent").Small().Outline().FillWidth().Disabled(busy).Clicked() {
				w.command("recent")
			}
			w.recentList(false)
		}
		return
	}
	root := s.Root()
	ui.Text(root.Name()).Bold().FontSize(14).Ellipsis().EllipsisTooltip(true)
	ui.Text(root.Path()).FontSize(12).Muted().Ellipsis().EllipsisTooltip(true)
	if s.Trusted() {
		ui.Text("Trusted this session").FontSize(12)
		if ui.Button("Revoke Trust").Small().Outline().FillWidth().Disabled(busy).Clicked() {
			ui.After(func() { w.changeTrust(false) })
		}
	} else {
		ui.Text("Restricted mode").FontSize(12)
		if ui.Button("Trust Folder…").Small().Outline().FillWidth().Disabled(busy).Clicked() {
			w.folder.trustPrompt = true
		}
	}
	if ui.Button("Switch Folder").Small().Outline().FillWidth().Disabled(busy).Clicked() {
		w.command("openFolder")
	}
	if ui.Button("Close Project").Small().Ghost().FillWidth().Disabled(busy).Clicked() {
		w.command("closeProject")
	}
	w.documentList()
}

func (w *Workbench) folderDialogs() {
	if s := w.folder.current; s != nil && w.folder.trustPrompt {
		ui.Modal(&w.folder.trustPrompt, "Trust this folder for this session?", ui.ModalSpec{
			Description: "Allow explicitly requested local tools for this folder. Tools run without a sandbox. Trust ends when you close or switch projects.",
		}, func() { ui.Paragraph(s.Root().Path(), 6) }, func() {
			if ui.Button("Stay Restricted").Outline().Clicked() {
				w.folder.trustPrompt = false
			}
			if ui.Button("Trust Once").Clicked() {
				w.folder.trustPrompt = false
				ui.After(func() { w.changeTrust(true) })
			}
		})
	}
	if w.folder.toolsPrompt {
		ui.Modal(&w.folder.toolsPrompt, "Leave the configured workspace?", ui.ModalSpec{
			Description: "Opening a folder stops the current language service and debugger. Command-line tool settings will not carry over to the new project.",
		}, func() { ui.Paragraph(w.folder.pending.Path(), 6) }, func() {
			if ui.Button("Cancel").Outline().Clicked() {
				w.folder.toolsPrompt = false
			}
			if ui.Button("Open in Restricted Mode").Clicked() {
				ui.After(func() { w.confirmProject(w.folder.pending) })
			}
		})
	}
}
