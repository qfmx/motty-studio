package workbench

import (
	"path/filepath"
	"strings"
	"unicode"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/settings"
	"motty/internal/workbench/icons"
)

const TitlebarHeight = 44
const railWidth = 40

// Studio's chrome is slightly lighter than its editing surfaces. Keep the
// original Light, Dark and System choices available for existing profiles.
func studioTheme() ui.Theme {
	t := ui.DarkTheme()
	rgb := gfx.RGB24
	t.Background = rgb(0x1e1f22)
	t.Foreground = rgb(0xdfe1e5)
	t.Card = rgb(0x1e1f22)
	t.CardForeground = t.Foreground
	t.CardElevated = rgb(0x34363a)
	t.Popover = rgb(0x2b2d30)
	t.PopoverForeground = t.Foreground
	t.Muted = rgb(0x2b2d30)
	t.MutedForeground = rgb(0xa1a7b1)
	t.Border = rgb(0x393b40)
	t.Hover = rgb(0x35383e)
	t.Input = rgb(0x484c56)
	t.Primary = rgb(0x3574f0)
	t.PrimaryForeground = rgb(0xffffff)
	t.Secondary = rgb(0x36383e)
	t.SecondaryForeground = t.Foreground
	t.Accent = rgb(0x2a4674)
	t.AccentForeground = rgb(0xebf1ff)
	t.Selection = rgb(0x2d5088)
	t.SelectionForeground = t.AccentForeground
	t.Ring = rgb(0x548af7)
	t.Success = rgb(0x73c981)
	t.Danger = rgb(0xf36b70)
	t.Info = rgb(0x82aeff)
	return t
}

func accent() gfx.Color {
	if ui.PageTheme().Background.Red > .5 {
		return gfx.RGB24(0x235dca)
	}
	return gfx.RGB24(0x79a8ff)
}

func fileGlyph(name string) (gfx.Icon, gfx.Color) {
	icon, ink := icons.File, ui.PageTheme().MutedForeground
	switch strings.ToLower(filepath.Ext(name)) {
	case ".go":
		icon, ink = icons.MitGo, gfx.RGB24(0x27b6d5)
	case ".mod", ".sum", ".work":
		icon, ink = icons.MitGo, accent()
	case ".md":
		icon, ink = icons.MitMarkdown, accent()
	case ".json":
		icon, ink = icons.MitJson, ui.PageTheme().WarningColor()
	case ".yaml", ".yml":
		icon, ink = icons.MitYaml, ui.PageTheme().Danger
	case ".toml":
		icon, ink = icons.MitToml, ui.PageTheme().WarningColor()
	case ".sh", ".bat", ".cmd":
		icon, ink = icons.SquareTerminal, ui.PageTheme().Success
	case ".gitignore", ".gitattributes":
		icon, ink = icons.MitGit, gfx.RGB24(0xf08057)
	case ".sql":
		icon, ink = icons.MitDatabase, accent()
	case ".xml":
		icon, ink = icons.MitXml, ui.PageTheme().WarningColor()
	case ".js":
		icon, ink = icons.MitJavascript, ui.PageTheme().WarningColor()
	case ".ts":
		icon, ink = icons.MitTypescript, accent()
	case ".py":
		icon, ink = icons.MitPython, accent()
	case ".rs":
		icon, ink = icons.MitRust, gfx.RGB24(0xf08057)
	}
	return icon, ink
}

func toolGlyph(id string) gfx.Icon {
	switch id {
	case "run":
		return icons.Play
	case "debug":
		return icons.Bug
	case "terminal":
		return icons.SquareTerminal
	case "problems":
		return icons.CircleAlert
	case "build":
		return icons.Wrench
	case "git":
		return icons.Waypoints
	case "services":
		return icons.Grid2x2
	}
	return icons.Ellipsis
}

func divider() {
	ui.Row().Width(1).Height(18).Shrink(0).Background(ui.PageTheme().Border).MarginLeft(4).MarginRight(4)
}

// Icon buttons retain a stable, descriptive accessibility name; the tooltip
// can include the user's current binding without changing that identity.
func chromeButton(label string, icon gfx.Icon, hint string, size float32, active, disabled bool) bool {
	t := ui.PageTheme()
	ink := t.Foreground
	bg := gfx.Color{}
	if active {
		bg = t.Accent
		ink = t.AccentForeground
	}
	if hint == "" {
		hint = label
	}
	return ui.Button(label).Icon(icon).IconOnly().Size(size, size).Shrink(0).Ghost().Radius(6).Background(bg).Color(ink).Hover(ui.Look{}.Background(t.Hover)).Disabled(disabled).Tooltip(hint).Clicked()
}

func (w *Workbench) showTool(id string) {
	w.active = toolWithID(id)
	w.layout.ToolsHidden = false
	w.focusNext = toolsPane
	if id == "terminal" {
		w.showTerminal()
	}
}

func (w *Workbench) toolRailButton(id string) {
	active := !w.layout.ToolsHidden && w.active.id == id
	name := toolWithID(id).label
	if chromeButton("Toggle "+name, toolGlyph(id), name, 32, active, false) {
		if active {
			w.toggleTools()
		} else {
			w.showTool(id)
		}
	}
}

func (w *Workbench) leftRail() {
	ui.Key("activity")
	ui.Column().Width(railWidth).Shrink(0).Items(ui.Center).Gap(5).PadY(3).Children(func() {
		label := "Hide Project"
		if w.layout.ProjectHidden {
			label = "Show Project"
		}
		if chromeButton(label, icons.FolderOpen, "Project  "+w.commandLabel("toggleProject"), 32, !w.layout.ProjectHidden, false) {
			w.command("toggleProject")
		}
		if chromeButton("Search Project", icons.Search, "Project search  "+w.commandLabel("search"), 32, w.search.open, !w.commandEnabled("search")) {
			w.command("search")
		}
		if chromeButton("Project history", icons.History, "Recent projects  "+w.commandLabel("recent"), 32, false, !w.commandEnabled("recent")) {
			w.command("recent")
		}
		ui.Spacer().Grow(1)
		for _, id := range []string{"debug", "run", "terminal", "problems", "git"} {
			w.toolRailButton(id)
		}
	})
}

func (w *Workbench) rightRail() {
	ui.Key("inspectors")
	ui.Column().Width(railWidth).Shrink(0).Items(ui.Center).PadY(3).Gap(5).Children(func() {
		if ui.PageBounds().Width >= inspectorMinWidth {
			for _, v := range []struct {
				id, name string
				icon     gfx.Icon
			}{{"structure", "Structure", icons.ListTree}, {"go", "Go tools", icons.MitGo}} {
				if chromeButton("Toggle "+v.name, v.icon, v.name, 32, w.inspectorID() == v.id, false) {
					if w.inspectorID() == v.id {
						w.layout.Inspector = "hidden"
					} else {
						w.layout.Inspector = v.id
					}
				}
			}
		}
		w.toolRailButton("services")
		if chromeButton("Split editor", icons.Columns2, `Split editor  Ctrl+\`, 32, w.groups != nil, !w.commandEnabled("split")) {
			if w.groups != nil {
				w.command("merge")
			} else {
				w.command("split")
			}
		}
		ui.Spacer().Grow(1)
		label := "Hide Tools"
		if w.layout.ToolsHidden {
			label = "Show Tools"
		}
		if chromeButton(label, icons.Rows2, "Tool window  "+w.commandLabel("toggleTools"), 32, !w.layout.ToolsHidden, false) {
			w.command("toggleTools")
		}
	})
}

func initials(name string) string {
	var letters []rune
	for _, word := range strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		for _, r := range word {
			letters = append(letters, unicode.ToUpper(r))
			break
		}
		if len(letters) == 2 {
			break
		}
	}
	if len(letters) == 0 {
		return "MS"
	}
	return string(letters)
}

// Keep the distinguishing tail of long project paths visible in the picker.
func menuPath(path string) string {
	r := []rune(path)
	if len(r) <= 46 {
		return path
	}
	return "…" + string(r[len(r)-45:])
}

func (w *Workbench) projectSwitcher(width float32) {
	name := "Motty Studio"
	if s := w.folder.current; s != nil {
		name = s.Root().Name()
	}
	ui.Key("project-picker")
	id := ui.ID()
	p := ui.Row().Width(min(width, ui.Canvas().TextWidth(name, 13)+67)).Height(32).PadX(6).Gap(6).Items(ui.Center).Radius(6).HitWith(id, "Switch projects", gfx.HitOptions{Role: gfx.RoleButton, Disabled: w.files.busy}).Hover(ui.Look{}.Background(ui.PageTheme().Hover))
	p.Children(func() {
		ui.Row().Size(22, 22).Shrink(0).Background(gfx.RGB24(0x5063d9)).Radius(5).Center().Children(func() { ui.Text(initials(name)).FontSize(10).Bold().Color(gfx.RGB24(0xffffff)) })
		ui.Text(name).FontSize(13).Bold().Grow(1).MinWidth(0).Ellipsis().EllipsisTooltip(true)
		ui.Icon(icons.ChevronDown).Size(13, 13).Shrink(0).Color(ui.PageTheme().MutedForeground)
	})
	if p.Clicked() {
		w.menus.project = !w.menus.project
	}
	ui.Menu(p, &w.menus.project, func(m *ui.MenuItems) {
		m.WidthRange(324, 400)
		w.menuCommand(m, "openFolder", "Open Folder…")
		w.menuCommand(m, "recent", "Manage Recent Projects…")
		if root := w.projectPath(); root != "" {
			m.Separator()
			m.Label("Current project")
			m.Item(filepath.Base(root)).Description(menuPath(root)).Icon(icons.FolderOpen).Checked(true)
		}
		n := 0
		for _, entry := range w.prefs.history.Projects {
			if entry.Path == w.projectPath() {
				continue
			}
			if n == 0 {
				m.Separator()
				m.Label("Recent projects")
			}
			n++
			icon := icons.FolderSolid
			if entry.Pinned {
				icon = icons.Pin
			}
			if m.Item(filepath.Base(entry.Path)).Icon(icon).Description(menuPath(entry.Path)).Clicked() {
				ui.After(func() { w.OpenProject(entry.Path) })
			}
			if n == 7 {
				break
			}
		}
		if w.folder.current != nil {
			m.Separator()
			w.menuCommand(m, "closeProject", "Close Project")
		}
	})
}

func (w *Workbench) toolbar() {
	left, right := ui.Canvas().TitlebarInsets()
	width := ui.PageBounds().Width - left - right
	t := ui.PageTheme()
	ui.Key("studio-toolbar")
	ui.Row().Height(TitlebarHeight).Shrink(0).PadLeft(9 + left).PadRight(7 + right).Gap(3).Items(ui.Center).Background(t.Muted).Children(func() {
		ui.Row().Size(24, 24).Shrink(0).Radius(6).Background(gfx.RGB24(0x13223a)).Center().Children(func() { ui.Icon(icons.CodeXml).Size(19, 19).Color(gfx.RGB24(0x73c6ff)) })
		w.fileMenu()
		if width >= 900 {
			w.mainMenus()
		}
		divider()
		w.projectSwitcher(min(215, width*.19))
		if width > 710 {
			divider()
			w.fileButtons()
			if width > 860 {
				divider()
				if w.doc.Actions(w.files.busy || w.files.batch != nil) {
					w.focusNext = editorPane
				}
			}
		}
		ui.Spacer().Grow(1)
		if width >= 1070 {
			status := "Go tools"
			if w.debug.config != nil {
				status = filepath.Base(w.debug.config.Dir)
			}
			if ui.Button(status).Icon(icons.MitGo).Small().Ghost().MaxWidth(144).Tooltip("Go tool settings").Disabled(w.files.busy).Clicked() {
				w.openGoSettings()
			}
		}
		if width >= 610 {
			if chromeButton("Debug workspace", icons.Bug, "Debug", 29, w.active.id == "debug" && !w.layout.ToolsHidden, false) {
				w.showTool("debug")
			}
			if w.debug.config != nil {
				cmd := debugStartAction
				icon := icons.Play
				name := "Start debugging"
				if w.debug.cancel != nil {
					cmd = debugStopAction
					icon = icons.CircleStop
					name = "Stop debugging"
				}
				if chromeButton(name, icon, name, 29, false, !w.debugEnabled(cmd)) {
					w.showTool("debug")
					ui.After(func() { w.runDebugAction(cmd) })
				}
			}
			divider()
		}
		if chromeButton("Search commands", icons.Search, "Search commands  "+w.commandLabel("commands"), 30, false, w.files.busy) {
			w.command("commands")
		}
		if chromeButton("Settings", icons.Settings, "Settings  "+w.commandLabel("settings"), 30, false, w.files.busy) {
			w.command("settings")
		}
	})
}

func (w *Workbench) openGoSettings() {
	ui.After(func() { w.openSettings(); w.prefs.dialog.query = "go tools" })
}

type menuState struct{ project, edit, view, navigate, tools bool }

func (w *Workbench) menuCommand(m *ui.MenuItems, id, label string) {
	item := m.Item(label).Disabled(!w.commandEnabled(id))
	if icon, ok := commandIcons[id]; ok {
		item = item.Icon(icon)
	}
	if b, ok := w.prefs.bindings[id]; ok {
		item = item.Keys(b.Modifiers, b.name)
	}
	if item.Clicked() {
		w.command(id)
	}
}

// Give menu triggers distinct accessible names from document and debugger actions.
func (w *Workbench) mainMenus() {
	for _, group := range []struct {
		name string
		open *bool
		ids  []string
	}{
		{"Edit", &w.menus.edit, []string{"find", "replace", "", "search", "quick"}},
		{"View", &w.menus.view, []string{"toggleProject", "toggleTools", "terminal", "", "split", "moveView", "merge"}},
		{"Navigate", &w.menus.navigate, []string{"tabBack", "tabForward", "reopenTab", "", "quick"}},
		{"Tools", &w.menus.tools, []string{"commands", "settings", "terminal"}},
	} {
		ui.Key(group.name)
		id := ui.ID()
		b := ui.Row().Height(28).PadX(7).Center().Radius(5).HitWith(id, group.name+" menu", gfx.HitOptions{Role: gfx.RoleButton}).Hover(ui.Look{}.Background(ui.PageTheme().Hover)).Focused(ui.Look{}.Border(ui.PageTheme().Ring))
		if *group.open {
			b.Background(ui.PageTheme().Accent)
		}
		b.Children(func() { ui.Text(group.name).FontSize(13).Bold() })
		if b.Clicked() {
			*group.open = !*group.open
		}
		ui.Menu(b, group.open, func(m *ui.MenuItems) {
			m.WidthRange(265, 300)
			for _, id := range group.ids {
				if id == "" {
					m.Separator()
					continue
				}
				for _, cmd := range settings.Commands {
					if cmd.ID == id {
						w.menuCommand(m, id, cmd.Label)
						break
					}
				}
			}
		})
	}
}

var commandIcons = map[string]gfx.Icon{
	"new":           icons.Plus,
	"open":          icons.File,
	"openFolder":    icons.FolderOpen,
	"recent":        icons.History,
	"closeProject":  icons.FolderUp,
	"save":          saveGlyph,
	"saveAs":        icons.FilePenLine,
	"saveAll":       icons.FileDown,
	"closeFile":     icons.X,
	"closeAll":      icons.ListX,
	"settings":      icons.Settings,
	"commands":      icons.Keyboard,
	"search":        icons.Search,
	"quick":         icons.FolderInput,
	"find":          icons.Search,
	"replace":       icons.ArrowRightLeft,
	"split":         icons.Columns2,
	"moveView":      icons.ArrowRightToLine,
	"merge":         icons.PanelLeft,
	"tabBack":       icons.ChevronLeft,
	"tabForward":    icons.ChevronRight,
	"reopenTab":     icons.History,
	"toggleProject": icons.FolderSolid,
	"toggleTools":   icons.Rows2,
	"terminal":      icons.SquareTerminal,
}

var saveGlyph = gfx.Icon{ViewBox: 24, Stroke: 1.9, Cap: gfx.CapRound, Join: gfx.JoinRound, Commands: []gfx.PathCommand{gfx.MoveTo(4, 3), gfx.LineTo(16, 3), gfx.LineTo(21, 8), gfx.LineTo(21, 21), gfx.LineTo(3, 21), gfx.LineTo(3, 3), gfx.ClosePath(), gfx.MoveTo(8, 3), gfx.LineTo(8, 9), gfx.LineTo(15, 9), gfx.LineTo(15, 3), gfx.MoveTo(7, 21), gfx.LineTo(7, 14), gfx.LineTo(17, 14), gfx.LineTo(17, 21)}}
