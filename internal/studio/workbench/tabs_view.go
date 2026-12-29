package workbench

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/workbench/icons"
)

// Build short, unambiguous titles only when the order or paths change.
// Include as many parent components as needed for e.g. a/src and b/src.
type tabTitle struct {
	id          int
	path, label string
	width       float32
}

func (w *Workbench) tabTitles() []tabTitle {
	t := w.tabs
	if len(t.titles) == len(w.entries) {
		for i, e := range w.entries {
			if t.titles[i].id != e.docID || t.titles[i].path != e.doc.Path() {
				break
			}
			if i == len(w.entries)-1 {
				return t.titles
			}
		}
	}
	t.seen = 0
	t.titles = make([]tabTitle, len(w.entries))
	groups := make(map[string][]int)
	for i, e := range w.entries {
		title := tabTitle{id: e.docID, path: e.doc.Path(), label: e.doc.Name()}
		if title.path == "" {
			title.label = e.label()
		} else {
			groups[title.label] = append(groups[title.label], i)
		}
		t.titles[i] = title
	}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		for _, i := range group {
			item := &t.titles[i]
			parent := filepath.ToSlash(filepath.Dir(item.path))
			parts := strings.Split(parent, "/")
			start := len(parts) - 1
			for _, j := range group {
				if j == i {
					continue
				}
				other := filepath.ToSlash(filepath.Dir(t.titles[j].path))
				for start > 0 && strings.HasSuffix(other, "/"+strings.Join(parts[start:], "/")) {
					start--
				}
			}
			item.label += " · " + strings.Join(parts[start:], "/")
		}
	}
	for i := range t.titles {
		item := &t.titles[i]
		item.width = min(210, max(108, ui.Canvas().TextWidth(item.label, 12)+62))
	}
	return t.titles
}

func (w *Workbench) dropTab(source, target gfx.ID) {
	t := w.tabs
	if !w.commandEnabled("closeFile") || source == target {
		return
	}
	from, to := t.hits[source], t.hits[target]
	i := slices.IndexFunc(w.entries, func(e *openDocument) bool { return e.docID == from })
	j := slices.IndexFunc(w.entries, func(e *openDocument) bool { return e.docID == to })
	if i < 0 || j < 0 {
		return
	}
	e := w.entries[i]
	t.keep(e)
	w.entries = slices.Delete(w.entries, i, i+1)
	w.entries = slices.Insert(w.entries, j, e)
	w.focusNext = editorPane
}

func (w *Workbench) tabBar() {
	t := w.tabs
	theme := ui.PageTheme()
	locked := !w.commandEnabled("closeFile")
	ui.Key("document-tabs")
	ui.Row().Height(34).Shrink(0).Items(ui.Center).Background(theme.Card).Children(func() {
		if toolIconButton("Back", icons.ChevronLeft, !w.commandEnabled("tabBack")) {
			w.command("tabBack")
		}
		if toolIconButton("Forward", icons.ChevronRight, !w.commandEnabled("tabForward")) {
			w.command("tabForward")
		}
		titles := w.tabTitles()
		if t.hits == nil {
			t.hits = make(map[gfx.ID]int)
		}
		clear(t.hits)
		area := ui.Scroll().Sideways().Scrollbars().ScrollbarSize(4).Grow(1).Basis(0).MinWidth(0).Height(34)
		scroll := area.ScrollState()
		var total float32
		for _, title := range titles {
			if title.id == w.docID && (t.seen != w.docID || t.viewport != scroll.ViewportWidth) {
				if total < scroll.OffsetX {
					scroll.ScrollToX(total)
				} else if total+title.width > scroll.OffsetX+scroll.ViewportWidth {
					scroll.ScrollToX(min(total, total+title.width-scroll.ViewportWidth))
				}
				t.seen, t.viewport = w.docID, scroll.ViewportWidth
			}
			total += title.width
		}
		area.Children(func() {
			ui.Row().Width(total).Height(34).Children(func() {
				for i, e := range w.entries {
					w.tabView(e, titles[i], locked)
				}
			})
		})
		if toolIconButton("New Tab", icons.Plus, locked) {
			w.command("new")
		}
		button := ui.Button("Tab Actions").Icon(icons.Ellipsis).IconOnly().Size(26, 26).Ghost().Disabled(locked).Tooltip("Tab Actions")
		if button.Clicked() {
			t.menu = !t.menu
		}
		ui.Menu(button, &t.menu, func(items *ui.MenuItems) {
			items.WidthRange(240, 240)
			for _, action := range []struct{ id, label string }{{"find", "Find"}, {"replace", "Replace"}, {"search", "Project Search"}, {"quick", "Quick Open"}, {"split", "Open in Other Group"}, {"moveView", "Move to Other Group"}, {"keepTab", "Keep Open"}, {"closeOthers", "Close Other Tabs"}, {"closeAll", "Close All Tabs"}, {"reopenTab", "Reopen Closed Tab"}} {
				item := items.Item(action.label).Disabled(!w.commandEnabled(action.id))
				if icon, ok := commandIcons[action.id]; ok {
					item = item.Icon(icon)
				}
				if chord, ok := w.prefs.bindings[action.id]; ok {
					item = item.Keys(chord.Modifiers, chord.name)
				}
				if item.Clicked() {
					w.command(action.id)
				}
			}
		})
	})
	line()
}

func (w *Workbench) tabView(e *openDocument, title tabTitle, locked bool) {
	t, theme := w.tabs, ui.PageTheme()
	active, preview := e == w.openDocument, e.docID == t.preview
	ui.KeyInt(e.docID)
	id := ui.ID()
	t.hits[id] = e.docID
	bg, ink := theme.Card, theme.MutedForeground
	if active {
		bg, ink = theme.Accent, theme.AccentForeground
	} else if ui.Canvas().Hovered() == id {
		bg = theme.Hover
	}
	if t.drag.Target() == id {
		bg = theme.Muted
	}
	hint := e.label()
	if preview {
		hint += " · Preview — double-click to keep open"
	}
	box := ui.Column().Width(title.width).Height(34).Shrink(0).Background(bg).HitWith(id, "Tab "+title.label, gfx.HitOptions{Role: gfx.RoleTab, Selected: active, Disabled: locked, SkipFocus: true, Description: hint}).Tooltip(hint)
	if !locked {
		box.DragSource(&t.drag).DropTarget(&t.drag, nil, w.dropTab)
	}
	if box.Clicked() {
		keep := box.DoubleClicked()
		ui.After(func() {
			if keep {
				t.keep(e)
			}
			w.selectDocument(e)
		})
	}
	box.Children(func() {
		mark := bg
		if active || t.drag.Target() == id {
			mark = accent()
		}
		ui.Row().Height(2).Background(mark)
		ui.Row().Height(32).Items(ui.Center).PadX(6).Gap(4).Children(func() {
			w.tabSymbol(e, preview, ink)
			label := ui.Text(title.label).FontSize(12).Grow(1).MinWidth(0).Ellipsis().Color(ink)
			if preview {
				label.Italic()
			}
			if ui.Button("Close tab "+title.label).Icon(icons.X).IconOnly().Size(21, 21).Ghost().Disabled(locked).Tooltip("Close " + e.label()).Clicked() {
				ui.After(func() { w.closeTab(e) })
			}
		})
	})
}

func (w *Workbench) tabSymbol(e *openDocument, preview bool, ink gfx.Color) {
	theme := ui.PageTheme()
	switch {
	case e.writes.failure != nil:
		ui.Icon(icons.CircleAlert).Size(14, 14).Color(theme.Danger)
	case e.writes.done != nil:
		ui.Icon(icons.FileClock).Size(14, 14).Color(ink)
	case e.doc.Dirty():
		ui.Text("●").FontSize(11).Color(theme.Primary)
	case preview:
		ui.Icon(icons.Eye).Size(14, 14).Color(ink)
	default:
		symbol, color := fileGlyph(e.doc.Name())
		ui.Icon(symbol).Size(18, 18).Color(color)
	}
}
