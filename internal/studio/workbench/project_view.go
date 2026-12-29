package workbench

import (
	"path/filepath"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/workbench/icons"
)

func (w *Workbench) fileMenu() {
	button := ui.Button("File").Small().Ghost().PadX(8).Disabled(w.files.busy)
	if button.Clicked() {
		w.folder.menu = !w.folder.menu
	}
	ui.Menu(button, &w.folder.menu, func(items *ui.MenuItems) {
		items.WidthRange(290, 320)
		if ui.PageBounds().Height < 580 {
			items.RowHeight(26)
		}
		item := func(id, label string) { w.menuCommand(items, id, label) }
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
		if ui.PageBounds().Height >= 580 && ui.PageBounds().Width < 1040 {
			item("find", "Find…")
			item("search", "Project Search…")
			item("quick", "Quick Open…")
			items.Separator()
		}
		item("settings", "Settings…")
		item("commands", "Search Commands…")
	})
}

func (w *Workbench) documentList() {
	line()
	ui.Row().Height(28).PadX(5).Items(ui.Center).Gap(6).Children(func() {
		ui.Icon(icons.PanelsTopLeft).Size(14, 14).Color(ui.PageTheme().MutedForeground)
		ui.Text("Open Documents").FontSize(12).Bold()
	})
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
		icon, ink := fileGlyph(e.doc.Name())
		t := ui.PageTheme()
		id := ui.ID()
		active := e == w.openDocument
		button := ui.Row().FillWidth().PadX(6).Height(25).Items(ui.Center).Gap(7).Radius(5).HitWith(id, name, gfx.HitOptions{Role: gfx.RoleButton, Selected: active, Disabled: w.files.busy || w.files.batch != nil}).Tooltip(tip).Hover(ui.Look{}.Background(t.Hover)).Focused(ui.Look{}.Border(t.Ring))
		color := t.Foreground
		if active {
			button.Background(t.Accent)
			color = t.AccentForeground
		}
		button.Children(func() {
			ui.Icon(icon).Size(16, 16).Shrink(0).Color(ink)
			ui.Text(name).Grow(1).MinWidth(0).FontSize(12).Color(color).Ellipsis()
		})
		if button.Clicked() {
			ui.After(func() { w.selectDocument(e) })
		}
	}
}

func (w *Workbench) folderPanel() {
	ui.Text("No project open").FontSize(13).Bold()
	ui.Paragraph("Open a local folder to start a project in restricted mode.", 4).FontSize(12).Muted()
	if ui.Button("Open Folder").Icon(icons.FolderOpen).Small().FillWidth().Disabled(w.files.busy).Clicked() {
		w.command("openFolder")
	}
	w.documentList()
	if len(w.prefs.history.Projects) > 0 {
		if ui.Button("Manage Recent").Icon(icons.History).Small().Outline().FillWidth().Disabled(w.files.busy).Clicked() {
			w.command("recent")
		}
		w.recentList(false)
	}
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
