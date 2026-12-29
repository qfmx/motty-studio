package workbench

import (
	"slices"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/editor"
	"motty/internal/workbench/icons"
)

// entries remains the only document registry (saves, LSP, breakpoints).
// The two groups own views and ordering, never copies of those documents.
type editorGroup struct {
	menu     bool
	order    []*openDocument
	views    map[*openDocument]*editor.Editor
	current  *openDocument
	seen     int
	viewport float32
}

type editorGroups struct {
	panes   [2]editorGroup
	side    int
	divider ui.SplitterState
	drag    ui.DragState
	hits    map[gfx.ID]groupHit
}

type groupHit struct {
	side int
	e    *openDocument
}

func (g *editorGroup) add(e *openDocument, v *editor.Editor) {
	if g.views == nil {
		g.views = map[*openDocument]*editor.Editor{}
	}
	if g.views[e] == nil {
		g.order = append(g.order, e)
	}
	g.views[e] = v
	g.current = e
}

func (g *editorGroup) remove(e *openDocument) {
	delete(g.views, e)
	g.order = slices.DeleteFunc(g.order, func(x *openDocument) bool { return x == e })
	if g.current == e {
		g.current = nil
		if len(g.order) > 0 {
			g.current = g.order[len(g.order)-1]
		}
	}
}

func (w *Workbench) startSplit() {
	if w.groups != nil {
		return
	}
	w.groups = &editorGroups{divider: ui.SplitterState{Ratio: .5}, hits: map[gfx.ID]groupHit{}}
	g := &w.groups.panes[0]
	for _, e := range w.entries {
		g.add(e, e.doc)
	}
	g.current = w.openDocument
}

func (w *Workbench) mergeGroups() {
	if w.groups == nil {
		return
	}
	for _, g := range w.groups.panes {
		for _, v := range g.views {
			v.OnActivate = nil
		}
	}
	w.groups = nil
	w.focusNext = editorPane
}

func (w *Workbench) focusGroup(side int, e *openDocument) {
	gs := w.groups
	if gs == nil || w.files.busy || w.files.batch != nil || w.doc.Composing() || e == nil || gs.panes[side].views[e] == nil {
		return
	}
	w.switchDebugSource(e.doc.Path(), e.doc.DiskStamp(), func() {
		if w.groups != gs {
			return
		}
		gs.side = side
		w.activate(e)
		w.focusNext = editorPane
	})
}

func (w *Workbench) groupSelection(e *openDocument) {
	gs := w.groups
	if gs == nil {
		return
	}
	g := &gs.panes[gs.side]
	if g.views[e] == nil {
		if gs.panes[1-gs.side].views[e] != nil {
			gs.side = 1 - gs.side
			g = &gs.panes[gs.side]
		} else {
			g.add(e, e.doc)
		}
	}
	g.current = e
	v := g.views[e]
	if e.doc != v {
		active := e == w.openDocument
		if active {
			w.unobserveSource()
		}
		e.doc = v
		v.Activate()
		e.displaySet = false
		if active {
			w.applyEditorPreferences()
			w.activateBreakpoints()
			w.observeSource()
		}
	}
}

func (w *Workbench) otherGroup(move bool) {
	if w.doc.Composing() || w.files.busy || w.files.batch != nil {
		return
	}
	w.startSplit()
	gs := w.groups
	e := w.openDocument
	w.tabs.keep(e)
	target := 1 - gs.side
	dst := &gs.panes[target]
	src := &gs.panes[gs.side]
	if dst.views[e] == nil {
		v := e.doc
		if !move {
			v = e.doc.NewView()
			v.Restore(e.doc.Position())
		}
		dst.add(e, v)
	}
	if move {
		src.remove(e)
	}
	gs.side = target
	w.activate(e)
	if len(src.order) == 0 {
		w.mergeGroups()
	}
	w.focusNext = editorPane
}

func (w *Workbench) closeView(side int, e *openDocument) {
	gs := w.groups
	if gs == nil || gs.panes[1-side].views[e] == nil {
		w.closeTab(e)
		return
	}
	if w.doc.Composing() {
		return
	}
	g := &gs.panes[side]
	g.remove(e)
	if e == w.openDocument && gs.side == side {
		gs.side = 1 - side
		w.activate(e)
	} else if e != w.openDocument {
		e.doc = gs.panes[1-side].views[e]
	}
	if len(g.order) == 0 {
		w.mergeGroups()
	}
}

// Reload replaces a document instance, not its group memberships.
func (w *Workbench) reloadViews(old, next *openDocument) {
	if w.groups == nil {
		return
	}
	first := true
	for i := range w.groups.panes {
		g := &w.groups.panes[i]
		v := g.views[old]
		if v == nil {
			continue
		}
		view := next.doc
		if !first {
			view = next.doc.NewView()
		}
		first = false
		view.Restore(v.Position())
		delete(g.views, old)
		g.views[next] = view
		g.order[slices.Index(g.order, old)] = next
		if g.current == old {
			g.current = next
		}
	}
}

func (w *Workbench) forgetViews(e *openDocument) {
	if gs := w.groups; gs != nil {
		for i := range gs.panes {
			gs.panes[i].remove(e)
		}
		if len(gs.panes[0].order) == 0 || len(gs.panes[1].order) == 0 {
			w.mergeGroups()
		}
	}
}

func (w *Workbench) dropView(src, dst gfx.ID) {
	gs := w.groups
	if gs == nil || w.doc.Composing() || w.files.busy || w.files.batch != nil {
		return
	}
	a, b := gs.hits[src], gs.hits[dst]
	if a.e == nil || b.e == nil || a == b {
		return
	}
	from, to := &gs.panes[a.side], &gs.panes[b.side]
	v := from.views[a.e]
	if v == nil {
		return
	}
	w.switchDebugSource(a.e.doc.Path(), a.e.doc.DiskStamp(), func() {
		if w.groups != gs {
			return
		}
		from.remove(a.e)
		if to.views[a.e] == nil {
			to.add(a.e, v)
			to.order = to.order[:len(to.order)-1]
			to.order = slices.Insert(to.order, slices.Index(to.order, b.e), a.e)
		}
		gs.side = b.side
		w.activate(a.e)
		if len(from.order) == 0 {
			w.mergeGroups()
		}
	})
}

func (w *Workbench) splitView() {
	gs := w.groups
	clear(gs.hits)
	titles := w.tabTitles()
	titleOf := make(map[*openDocument]tabTitle, len(titles))
	for i, e := range w.entries {
		titleOf[e] = titles[i]
	}
	for side := range 2 {
		g := &gs.panes[side]
		ui.KeyInt(side)
		box := ui.Column().MinWidth(0)
		if side == 0 {
			box.Width(gs.divider.Pos).Shrink(0)
		} else {
			box.Grow(1).Basis(0)
		}
		box.Children(func() {
			ui.Row().Height(34).Items(ui.Center).Children(func() {
				if ui.PageBounds().Width < 830 {
					w.compactTabs(gs, side, titleOf)
				} else {
					area := ui.Scroll().Sideways().Grow(1).Basis(0).MinWidth(0).Height(34)
					scroll := area.ScrollState()
					var total float32
					for _, e := range g.order {
						title := titleOf[e]
						if g.current == e && (g.seen != e.docID || g.viewport != scroll.ViewportWidth) {
							if total < scroll.OffsetX || scroll.ViewportWidth < title.width*1.5 {
								scroll.ScrollToX(total)
							} else if total+title.width > scroll.OffsetX+scroll.ViewportWidth {
								scroll.ScrollToX(min(total, total+title.width-scroll.ViewportWidth))
							}
							g.seen, g.viewport = e.docID, scroll.ViewportWidth
						}
						total += title.width
					}
					area.Children(func() {
						ui.Row().Width(total).Height(34).Children(func() {
							for _, e := range g.order {
								w.groupTab(gs, side, e, titleOf[e])
							}
						})
					})
				}
				if ui.Button("Move to other group").Icon(icons.ArrowRightLeft).IconOnly().Size(26, 26).Ghost().Tooltip("Move to other group").Clicked() {
					ui.After(func() {
						w.focusGroup(side, g.current)
						if w.openDocument == g.current {
							w.otherGroup(true)
						}
					})
				}
				if ui.Button("Merge groups").Icon(icons.PanelLeft).IconOnly().Size(26, 26).Ghost().Tooltip("Merge groups").Clicked() {
					ui.After(w.mergeGroups)
				}
			})
			e := g.current
			v := g.views[e]
			active := gs.side == side
			focus := active && w.focusNext == editorPane
			if focus {
				w.focusNext = 0
			}
			v.OnActivate = nil
			if !active {
				v.OnActivate = func() { w.focusGroup(side, e) }
			}
			ui.KeyInt(e.docID)
			line()
			ui.Column().Grow(1).MinHeight(0).Children(func() { w.editorSource(v, focus, !active || w.files.busy) })
		})
		if side == 0 {
			ui.Splitter(&gs.divider).Mins(145, 145).Label("Resize editors")
		}
	}
}

// At minimum width a group has room for one label, not a clipped strip.
func (w *Workbench) compactTabs(gs *editorGroups, side int, titles map[*openDocument]tabTitle) {
	g := &gs.panes[side]
	e := g.current
	ui.Key("group-tabs")
	id := ui.ID()
	b := ui.Row().Height(30).PadX(5).Gap(4).Items(ui.Center).Grow(1).MinWidth(0).Basis(0).HitWith(id, "Choose tab: "+e.label(), gfx.HitOptions{Role: gfx.RoleButton}).Radius(5).Hover(ui.Look{}.Background(ui.PageTheme().Hover))
	if gs.side == side {
		b.Background(ui.PageTheme().Accent)
	}
	b.Children(func() {
		w.tabSymbol(e, false, ui.PageTheme().MutedForeground)
		ui.Text(titles[e].label).FontSize(12).MinWidth(0).Grow(1).Ellipsis()
		ui.Icon(icons.ChevronDown).Size(12, 12)
	})
	if b.Clicked() {
		g.menu = !g.menu
	}
	ui.Menu(b, &g.menu, func(m *ui.MenuItems) {
		for _, entry := range g.order {
			icon, _ := fileGlyph(entry.doc.Name())
			if m.Item(titles[entry].label).Icon(icon).Checked(entry == e).Clicked() {
				ui.After(func() { w.focusGroup(side, entry) })
			}
		}
		m.Separator()
		if m.Item("Close view").Icon(icons.X).Disabled(!w.commandEnabled("closeFile")).Clicked() {
			ui.After(func() { w.closeView(side, e) })
		}
	})
}

func (w *Workbench) groupTab(gs *editorGroups, side int, e *openDocument, title tabTitle) {
	t := ui.PageTheme()
	current := gs.panes[side].current == e
	bg, ink := t.Card, t.MutedForeground
	ui.KeyInt(e.docID)
	id := ui.ID()
	gs.hits[id] = groupHit{side, e}
	if current {
		ink = t.Foreground
		bg = t.Muted
		if gs.side == side {
			bg, ink = t.Accent, t.AccentForeground
		}
	}
	if gs.drag.Target() == id {
		bg = t.Hover
	}
	locked := !w.commandEnabled("closeFile")
	box := ui.Column().Width(title.width).Height(34).Shrink(0).HitWith(id, "Tab "+title.label, gfx.HitOptions{Role: gfx.RoleTab, Selected: current, Disabled: locked, SkipFocus: true}).Background(bg).Tooltip(e.label())
	if !locked {
		box.DragSource(&gs.drag).DropTarget(&gs.drag, nil, w.dropView)
	}
	if box.Clicked() {
		ui.After(func() { w.focusGroup(side, e) })
	}
	box.Children(func() {
		mark := bg
		if current && gs.side == side {
			mark = accent()
		}
		ui.Row().Height(2).Background(mark)
		ui.Row().Height(32).PadX(6).Gap(4).Items(ui.Center).Children(func() {
			w.tabSymbol(e, false, ink)
			ui.Text(title.label).FontSize(12).Color(ink).Grow(1).MinWidth(0).Ellipsis()
			if ui.Button("Close view").Icon(icons.X).IconOnly().Size(21, 21).Ghost().Tooltip("Close view").Disabled(locked).Clicked() {
				ui.After(func() { w.closeView(side, e) })
			}
		})
	})
}
