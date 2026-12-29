package workbench

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/settings"
	"motty/internal/workbench/icons"
)

type settingsDialog struct {
	open                        bool
	query, root, scope, warning string
	user, project               settings.Values
	inputs                      map[string]*string // stable field identities across search and repaint
}

func (w *Workbench) openSettings() {
	p := &w.prefs
	root := w.projectPath()
	d := settingsDialog{open: true, root: root, user: settings.Values{}, project: settings.Values{}}
	maps.Copy(d.user, p.config.User)
	maps.Copy(d.project, p.config.Projects[root])
	d.load("")
	p.dialog = d
}
func (d *settingsDialog) layer() settings.Values {
	if d.scope != "" {
		return d.project
	}
	return d.user
}
func (d *settingsDialog) load(scope string) {
	d.scope = scope
	d.warning = ""
	current := settings.Config{User: d.user, Projects: map[string]settings.Values{d.root: d.project}}.Effective(scope)
	d.inputs = make(map[string]*string, len(current))
	for id, value := range current {
		d.inputs[id] = &value
	}
}
func (d *settingsDialog) origin(id string) string {
	if _, ok := d.project[id]; ok && d.scope != "" {
		return "Project"
	}
	if _, ok := d.user[id]; ok {
		return "User"
	}
	return "Default"
}

func (w *Workbench) applyDraft() {
	p := &w.prefs
	d := &p.dialog
	candidate := p.config.With("", d.user)
	if d.root != "" {
		candidate = candidate.With(d.root, d.project)
	}
	for _, values := range []settings.Values{candidate.User, candidate.Projects[d.root]} {
		for _, cmd := range settings.Commands {
			if raw, ok := values[cmd.ID]; ok {
				key, err := settings.Normalize(raw)
				if err != nil {
					d.warning = fmt.Sprintf("%s: %v", cmd.Label, err)
					return
				}
				values[cmd.ID] = key
			}
		}
	}
	if err := candidate.Validate(); err != nil {
		d.warning = err.Error()
		return
	}
	oldTools := w.selectedTools()
	d.open = false
	p.config = candidate
	p.configFile.Save(candidate)
	w.applyPreferences()
	w.draftsChanged()
	w.files.status = "Settings applied"
	if w.discovery.cancel != nil && !maps.Equal(oldTools, w.selectedTools()) && w.debug.cancel == nil {
		w.detachTools()
		w.files.status = "Go paths changed · detect and restart in Services"
	}
}

func (w *Workbench) preferenceDialogs() {
	p := &w.prefs
	d := &p.dialog
	ui.Modal(&d.open, "Settings", ui.ModalSpec{Width: 660}, func() {
		ui.Row().Gap(8).Height(32).Items(ui.Center).Children(func() {
			ui.TextField(&d.query, "Search settings", "Search settings and shortcuts").Icon(icons.Search).Grow(1).Height(30)
			if d.root != "" {
				if ui.Button("User").Small().Disabled(d.scope == "").Clicked() {
					d.load("")
				}
				if ui.Button("Project").Small().Tooltip(d.root).Disabled(d.scope != "").Clicked() {
					d.load(d.root)
				}
			}
		})
		info := "User defaults · Project overrides take precedence"
		if d.scope != "" {
			info = "Project · " + d.scope
		}
		if err := p.configFile.Err(); err != nil {
			info = err.Error()
		}
		ui.Text(info).FontSize(12).Muted().Ellipsis().EllipsisTooltip(true)
		filter := strings.ToLower(strings.TrimSpace(d.query))
		ui.Key("settings-list")
		ui.Scroll().Height(min(340, ui.PageBounds().Height-248)).FillWidth().Children(func() {
			ui.Column().FillWidth().Gap(4).PadX(4).Children(func() {
				found := false
				for _, opt := range settings.Options {
					if !strings.Contains(strings.ToLower("editor appearance "+opt.Label+" "+opt.ID), filter) {
						continue
					}
					if !found {
						paneHeading("Appearance & editor")
					}
					found = true
					d.setting(opt.ID, opt.Label, opt.Choices)
					if opt.ID == "snapshots" {
						ui.Text("Private profile / sessions / drafts · kept until saved or discarded").FontSize(11).Muted()
					}
				}
				if strings.Contains("search exclude patterns", filter) {
					d.setting("searchExclude", "Search exclusions", nil)
					found = true
				}
				if strings.Contains("go tools sdk gopls dlv debugger", filter) {
					w.toolSettings(d)
					found = true
				}
				first := true
				for _, cmd := range settings.Commands {
					if !strings.Contains(strings.ToLower("keyboard shortcuts "+cmd.Label+" "+w.commandLabel(cmd.ID)), filter) {
						continue
					}
					if first {
						paneHeading("Keyboard shortcuts")
						ui.Text("Ctrl + optional Alt / Shift + letter or digit. Clear to unbind.").FontSize(12).Muted()
						first = false
					}
					found = true
					d.setting(cmd.ID, cmd.Label, nil)
				}
				if !found {
					ui.Text("No matching settings").Muted()
				}
			})
		})
		if d.warning != "" {
			ui.Text(d.warning).Bold().FontSize(12).Ellipsis().EllipsisTooltip(true)
		}
	}, func() {
		if ui.Button("Restore Defaults").Ghost().Clicked() {
			clear(d.layer())
			d.load(d.scope)
		}
		if ui.Button("Cancel").Outline().Clicked() {
			d.open = false
		}
		if ui.Button("Apply").Clicked() {
			ui.After(w.applyDraft)
		}
	})
	w.recentDialog()
	ui.Modal(&p.paletteOpen, "Search Commands", ui.ModalSpec{Width: 540}, func() {
		ui.TextField(&p.commandQuery, "Find command", "Type a command name").Icon(icons.Search).FillWidth()
		query := strings.ToLower(strings.TrimSpace(p.commandQuery))
		ui.Scroll().Height(min(340, ui.PageBounds().Height-190)).FillWidth().Children(func() {
			ui.Column().FillWidth().Children(func() {
				found := false
				for _, cmd := range settings.Commands {
					if cmd.ID == "commands" || !strings.Contains(strings.ToLower(cmd.Label), query) {
						continue
					}
					found = true
					ui.Key(cmd.ID)
					ui.Row().Gap(8).Items(ui.Center).Children(func() {
						button := ui.Button(cmd.Label).Small().Ghost().TextStart().Grow(1).Disabled(!w.commandEnabled(cmd.ID))
						if icon, ok := commandIcons[cmd.ID]; ok {
							button = button.Icon(icon)
						}
						if button.Clicked() {
							p.paletteOpen = false
							w.command(cmd.ID)
						}
						ui.Text(w.commandLabel(cmd.ID)).Width(125).Muted().FontSize(12)
					})
				}
				if !found {
					ui.Text("No matching commands").Muted()
				}
			})
		})
	}, nil)
}

func (d *settingsDialog) setting(id, label string, choices []string) {
	ui.Key(id)
	ui.Row().Gap(10).Height(32).Items(ui.Center).Children(func() {
		ui.Text(label).FontSize(13).Grow(1)
		ui.Text(d.origin(id)).Width(64).Muted().FontSize(12)
		value := d.inputs[id]
		var changed bool
		if choices != nil {
			changed = ui.Select(value, choices, func(v string) string { return v }).Label(label).Small().Width(182).ListMaxHeight(184).Changed()
		} else {
			hint := "Unbound"
			field := label + " shortcut"
			if slices.Contains(settings.GoTools, id) {
				hint = "Auto · absolute path"
				field = label
			} else if id == "searchExclude" {
				hint = "vendor,*.log"
				field = label
			}
			changed = ui.TextField(value, field, hint).Width(182).Height(28).Changed()
		}
		if changed {
			d.layer()[id] = *value
			d.warning = ""
		}
		_, overridden := d.layer()[id]
		if ui.Button("Reset").Small().Ghost().Disabled(!overridden).Clicked() {
			delete(d.layer(), id)
			d.load(d.scope)
		}
	})
}
