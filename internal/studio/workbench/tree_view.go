package workbench

import (
	"path/filepath"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/base"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/workbench/icons"
)

func (t *projectTree) node(i int) ui.TreeNode {
	n := t.rows[i]
	return ui.TreeNode{Depth: n.depth, Branch: n.Type.IsDir(), Expanded: n.expanded, Selected: t.view.Selected() == i}
}

func (w *Workbench) treeContent(i int) {
	t := w.folder.tree
	n := t.rows[i]
	theme := ui.PageTheme()
	ink, symbol := theme.Foreground, theme.MutedForeground
	icon := icons.File
	suffix := ""
	switch {
	case n.Type.IsDir():
		icon = icons.FolderSolid
		if n.expanded {
			icon = icons.FolderOpen
		}
		switch {
		case n.err != nil:
			icon, symbol, suffix = icons.CircleAlert, theme.Danger, "Retry"
		case t.jobs[n] != nil:
			suffix = "Loading…"
		case n.expanded && len(n.children) == 0:
			suffix = "Empty"
		}
	case !n.Type.IsRegular():
		icon, ink, suffix = icons.Link, theme.MutedForeground, "Skipped"
	}
	if t.view.Selected() == i {
		ink, symbol = theme.AccentForeground, theme.AccentForeground
	}
	if !n.Type.IsDir() {
		ui.Spacer().Width(14).Shrink(0)
	}
	ui.Icon(icon).Size(14, 14).Shrink(0).Color(symbol)
	name := ui.Text(n.Name).FontSize(12).Color(ink).Grow(1).MinWidth(0).Ellipsis().EllipsisTooltip(true).LabelFor(t.view.RowID(i))
	ui.ContextMenu(name, func(items *ui.MenuItems) { w.nodeActions(items, n) })
	if suffix != "" {
		ui.Text(suffix).FontSize(11).Color(symbol)
	}
}

func toolIconButton(name string, icon gfx.Icon, disabled bool) bool {
	return ui.Button(name).Icon(icon).IconOnly().Size(26, 26).Ghost().Disabled(disabled).Tooltip(name).Clicked()
}

func (w *Workbench) projectFiles() {
	t, s := w.folder.tree, w.folder.current
	busy := w.files.busy || w.files.batch != nil
	ui.Row().Height(34).PadX(6).Items(ui.Center).Children(func() {
		w.operationMenu(busy)
		if toolIconButton("Refresh Folder", icons.RotateCw, busy) {
			ui.After(t.refresh)
		}
		if toolIconButton("Locate Current File", icons.LocateFixed, busy || w.doc.Path() == "") {
			ui.After(w.locateDocument)
		}
		if toolIconButton("Copy Relative Path", icons.Copy, busy) {
			path := filepath.ToSlash(t.selected().relative)
			ui.After(func() {
				if err := app.SetClipboardText(path); err != nil {
					w.files.status = "Copy failed: " + err.Error()
				} else {
					w.files.status = "Copied " + path
				}
			})
		}
	})
	line()
	// Keep disclosure arrows active during reads: folding cancels that subtree.
	if t.focus {
		t.view.ScrollIntoView(t.view.Selected())
	}
	t.view.SelectedForeground = ui.PageTheme().AccentForeground
	t.view.CanDrop = func(from, to int, where ui.TreeDrop) bool {
		if busy || where != base.TreeDropInside || from <= 0 || to < 0 || from >= len(t.rows) || to >= len(t.rows) || !t.rows[to].Type.IsDir() {
			return false
		}
		for n := t.rows[to]; n != nil; n = n.parent {
			if n == t.rows[from] {
				return false
			}
		}
		return true
	}
	ui.Tree(&t.view, len(t.rows), t.view.Label, w.treeContent).Grow(1).Basis(0).MinHeight(0).FillWidth().Scrollbars().Label("Project files")
	if t.focus {
		ui.Canvas().RequestFocus(t.view.RowID(t.view.Selected()))
		t.focus = false
	} else if t.view.HasFocus() {
		// Viva Left/Right moves focus to a parent/child without changing the
		// list selection. Keep the highlighted row and Copy Relative Path aligned.
		first, last := t.view.Visible()
		for i := max(0, first); i <= last && i < len(t.rows); i++ {
			if ui.Canvas().Focused() == t.view.RowID(i) {
				if t.view.Selected() != i {
					t.view.Select(i)
					w.files.wake()
				}
				break
			}
		}
	}
	if !busy {
		if drop, ok := t.view.Dropped(); ok && t.view.CanDrop(drop.From, drop.To, drop.Where) {
			n, dest := t.rows[drop.From], t.rows[drop.To]
			ui.After(func() { w.prepareOperation(n, "Move", filepath.Join(dest.relative, n.Name)) })
		} else if i, ok := t.view.Toggled(); ok {
			n := t.rows[i]
			ui.After(func() { t.toggle(n) })
		} else if i, ok := t.view.Chosen(); ok {
			n := t.rows[i]
			info, _ := ui.Canvas().ClickInfo()
			preview := info.Clicks == 1
			ui.After(func() { w.chooseTreeNode(n, preview) })
		}
	}
	ui.Scroll().HeightPercent(25).MaxHeight(132).MinHeight(54).FillWidth().Children(func() {
		ui.Column().FillWidth().PadX(8).Gap(4).Children(w.documentList)
	})
	line()
	ui.Row().Height(32).PadX(6).Items(ui.Center).Children(func() {
		if s.Trusted() {
			ui.Text("Trusted · " + s.Root().Path()).FontSize(11).Grow(1).Ellipsis().EllipsisTooltip(true)
			if toolIconButton("Revoke Trust", icons.Shield, busy) {
				ui.After(func() { w.changeTrust(false) })
			}
		} else {
			ui.Text("Restricted · " + s.Root().Path()).FontSize(11).Grow(1).Ellipsis().EllipsisTooltip(true)
			if toolIconButton("Trust Folder…", icons.Lock, busy) {
				w.folder.trustPrompt = true
			}
		}
		if toolIconButton("Switch Folder", icons.FolderInput, busy) {
			w.command("openFolder")
		}
		if toolIconButton("Close Project", icons.X, busy) {
			w.command("closeProject")
		}
	})
}
