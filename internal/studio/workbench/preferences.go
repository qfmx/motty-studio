package workbench

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/keymap"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/settings"
	"motty/internal/studio/workspace"
)

type binding struct {
	keymap.Chord
	name, label string
}

type preferences struct {
	profile                 string
	config                  settings.Config
	history                 settings.History
	configFile              *settings.File[settings.Config]
	historyFile             *settings.File[settings.History]
	theme                   ui.Theme
	effective               settings.Values
	bindings                map[string]binding
	dialog                  settingsDialog
	recentOpen, clearRecent bool
	unavailable             map[string]bool
	paletteOpen             bool
	commandQuery            string
}

// LoadPreferences runs before opening the window, never from the paint path.
func (w *Workbench) LoadPreferences(dir string) {
	w.prefs.profile = dir
	w.restoreSession(loadSession(dir, workspace.Root{}, w.files.wake))
	w.loadDebugBreakpoints()
	p := &w.prefs
	p.configFile, p.config = settings.Open(filepath.Join(dir, "settings.json"), settings.Config{Version: settings.Version}, w.files.wake)
	p.historyFile, p.history = settings.Open(filepath.Join(dir, "recent.json"), settings.History{Version: settings.Version}, w.files.wake)
	w.applyPreferences()
}

func (w *Workbench) ClosePreferences() error {
	w.finishSession(w.cleanExit)()
	p := &w.prefs
	p.configFile.Close()
	p.historyFile.Close()
	w.bpDisk.file.Close()
	return errors.Join(p.configFile.Err(), p.historyFile.Err(), w.bpDisk.err())
}

func (w *Workbench) projectPath() string {
	if s := w.folder.current; s != nil {
		return s.Root().Path()
	}
	return ""
}

// Theme returns the live palette pointer used by Viva for every paint.
func (w *Workbench) Theme() *ui.Theme { return &w.prefs.theme }
func (w *Workbench) RefreshTheme() {
	mode := w.prefs.effective["theme"]
	if mode == "Studio" {
		w.prefs.theme = studioTheme()
	} else if mode == "Dark" || mode == "System" && app.SystemAppearance() == app.AppearanceDark {
		w.prefs.theme = ui.DarkTheme()
	} else {
		w.prefs.theme = ui.LightTheme()
	}
}

func (w *Workbench) applyPreferences() {
	p := &w.prefs
	values := p.config.Effective(w.projectPath())
	p.effective = values
	p.bindings = make(map[string]binding, len(settings.Commands))
	for _, cmd := range settings.Commands {
		value := values[cmd.ID]
		if value == "" {
			continue
		}
		mods := ui.Primary
		if strings.Contains(value, "Alt+") {
			mods |= ui.Alt
		}
		if strings.Contains(value, "Shift+") {
			mods |= ui.Shift
		}
		chord, _ := keymap.Parse(mods, value[len(value)-1:])
		p.bindings[cmd.ID] = binding{chord, chord.Name(), chord.Label()}
	}
	w.RefreshTheme()
	for _, e := range w.entries {
		e.displaySet = false
	}
	w.applyEditorPreferences()
}

func (w *Workbench) applyEditorPreferences() {
	// Re-activating a tab must not reset its temporary zoom or reveal its
	// caret at the expense of the user’s saved scroll position.
	if w.displaySet {
		return
	}
	w.displaySet = true
	v := w.prefs.effective
	size, _ := strconv.Atoi(v["fontSize"])
	width, _ := strconv.Atoi(v["tabWidth"])
	w.doc.SetDisplay(size, width, v["indentGuides"] == "On", v["currentLine"] == "On")
}

func (w *Workbench) commandLabel(id string) string { return w.prefs.bindings[id].label }

func (w *Workbench) shortcuts() {
	if w.doc.Composing() {
		return
	}
	if ui.Shortcut(ui.Alt, "f12") {
		w.showTerminal()
		return
	}
	if w.terminalFocused() {
		return
	}
	if w.finder.open {
		if ui.Shortcut(0, "f3") {
			w.findStep(1)
		}
		if ui.Shortcut(ui.Shift, "f3") {
			w.findStep(-1)
		}
	}
	if ui.Shortcut(ui.Primary, `\`) {
		w.command("split")
	}
	for _, cmd := range settings.Commands {
		if chord, ok := w.prefs.bindings[cmd.ID]; ok && ui.Shortcut(chord.Modifiers, chord.name) {
			w.command(cmd.ID)
		}
	}
}

func (w *Workbench) commandEnabled(id string) bool {
	if w.files.batch != nil || w.files.conflict || w.files.comparing {
		return false
	}
	switch id {
	case "keepTab":
		return !w.files.busy && w.tabs.preview == w.docID
	case "closeOthers":
		return !w.files.busy && len(w.entries) > 1
	case "reopenTab":
		return !w.files.busy && len(w.tabs.closed) > 0
	case "tabBack":
		return !w.files.busy && w.tabs.current > 0
	case "tabForward":
		return !w.files.busy && w.tabs.current+1 < len(w.tabs.history)
	case "search", "quick", "closeProject":
		return !w.files.busy && w.folder.current != nil
	case "toggleProject", "toggleTools", "focusProject", "focusEditor", "focusTools":
		return true
	default:
		return !w.files.busy
	}
}

// Menu, shortcut and command search share the same enablement and actions.
func (w *Workbench) command(id string) {
	if !w.commandEnabled(id) {
		return
	}
	switch id {
	case "search", "quick":
		ui.After(func() { w.startSearch(id == "quick") })
	case "find", "replace":
		ui.After(func() { w.startFind(id == "replace") })
	case "terminal":
		w.showTerminal()
	case "split", "moveView":
		ui.After(func() { w.otherGroup(id == "moveView") })
	case "merge":
		ui.After(w.mergeGroups)
	case "focusProject":
		w.layout.ProjectHidden = false
		w.focusNext = projectPane
	case "focusEditor":
		w.focusNext = editorPane
	case "focusTools":
		w.layout.ToolsHidden = false
		w.focusNext = toolsPane
	case "toggleProject":
		w.toggleProject()
	case "toggleTools":
		w.toggleTools()
	case "new":
		ui.After(w.newDocument)
	case "open":
		ui.After(w.chooseOpen)
	case "save", "saveAs":
		ui.After(func() { w.save(w.openDocument, id == "saveAs") })
	case "saveAll":
		ui.After(w.saveAll)
	case "closeFile", "closeAll":
		ui.After(func() { w.closeDocuments(id == "closeAll") })
	case "keepTab":
		ui.After(func() { w.tabs.keep(w.openDocument); w.focusNext = editorPane })
	case "closeOthers":
		ui.After(w.closeOtherTabs)
	case "reopenTab":
		ui.After(w.reopenTab)
	case "tabBack":
		ui.After(func() { w.navigateTab(-1) })
	case "tabForward":
		ui.After(func() { w.navigateTab(1) })
	case "openFolder":
		ui.After(w.chooseFolder)
	case "closeProject":
		ui.After(w.closeProject)
	case "settings":
		ui.After(w.openSettings)
	case "recent":
		ui.After(func() { w.prefs.recentOpen = true; w.prefs.clearRecent = false })
	case "commands":
		ui.After(func() { w.prefs.commandQuery = ""; w.prefs.paletteOpen = true })
	}
}
