package workbench

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/workspace"
	"motty/internal/workbench/icons"
)

type operationDialog struct {
	menu, open bool
	op         workspace.Operation
	session    *workspace.Session
}

func (w *Workbench) operationMenu(busy bool) {
	d := &w.fileOp
	t := w.folder.tree
	n := t.selected()
	ui.Key("project-actions")
	id := ui.ID()
	button := ui.Row().Width(76).Shrink(0).Height(27).PadX(4).Gap(5).Items(ui.Center).Radius(5).HitWith(id, "Project…", gfx.HitOptions{Role: gfx.RoleButton, Disabled: busy || w.saving()}).Hover(ui.Look{}.Background(ui.PageTheme().Hover)).Tooltip("Project actions")
	button.Children(func() {
		ui.Text("Project").Bold().FontSize(13)
		ui.Icon(icons.ChevronDown).Size(12, 12).Color(ui.PageTheme().MutedForeground)
	})
	if button.Clicked() {
		d.menu = !d.menu
	}
	ui.Menu(button, &d.menu, func(items *ui.MenuItems) { w.nodeActions(items, n) })
}

func (w *Workbench) nodeActions(items *ui.MenuItems, n *treeNode) {
	t := w.folder.tree
	if t == nil || w.folder.current == nil {
		return
	}
	if items.Item("Open Terminal Here").Disabled(!w.folder.current.Trusted()).Clicked() {
		dir := n.relative
		if !n.Type.IsDir() {
			dir = filepath.Dir(dir)
		}
		ui.After(func() { w.newConsole("PowerShell", dir) })
	}
	for _, kind := range []string{"New file", "New folder", "Move", "Recycle"} {
		label := kind
		if kind == "Move" {
			label = "Rename / Move"
		}
		if kind == "Recycle" && runtime.GOOS != "windows" {
			label = "Recycle Bin unavailable"
		}
		if items.Item(label).Disabled(w.files.busy || w.saving() || (n == t.root && (kind == "Move" || kind == "Recycle")) || kind == "Recycle" && runtime.GOOS != "windows").Clicked() {
			ui.After(func() { w.prepareOperation(n, kind, "") })
		}
	}
}

func (w *Workbench) prepareOperation(n *treeNode, kind, target string) {
	s := w.folder.current
	if s == nil || w.files.busy || w.saving() || w.files.batch != nil {
		return
	}
	op := workspace.Operation{Kind: kind, From: n.relative, To: target}
	show := func() { w.fileOp = operationDialog{open: true, session: s, op: op} }
	if kind == "New file" || kind == "New folder" {
		dir := n.relative
		if !n.Type.IsDir() {
			dir = filepath.Dir(dir)
		}
		if dir != "." {
			op.To = dir + string(filepath.Separator)
		}
		show()
		return
	}
	if target == "" && kind == "Move" {
		op.To = n.relative
	}
	w.runFile("Checking source", func() fileResult {
		var err error
		op.Source, op.Count, err = s.Root().InspectSource(op.From, kind == "Recycle")
		return fileResult{err: err, after: show}
	})
}

func (w *Workbench) operationView() {
	d := &w.fileOp
	if !d.open {
		return
	}
	if d.session != w.folder.current {
		d.open = false
		return
	}
	op := &d.op
	src := filepath.Join(w.projectPath(), op.From)
	desc := op.From
	blocked := w.files.busy || w.saving() || w.files.batch != nil || w.doc.Composing() || w.debug.cancel != nil
	if op.Kind == "Recycle" {
		desc = fmt.Sprintf("Move %s (%d items) to Recycle Bin?", op.From, op.Count)
	}
	ui.Modal(&d.open, op.Kind, ui.ModalSpec{Width: 580, Description: desc}, func() {
		if op.Kind != "Recycle" {
			ui.TextField(&op.To, "Project-relative path", "Relative path including file name").FillWidth()
		}
		if op.Source != nil {
			ui.Scroll().Height(95).Children(func() {
				ui.Column().Children(func() {
					for _, e := range w.entries {
						if _, ok := under(src, e.doc.Path()); ok {
							label := e.label()
							if e.doc.Dirty() {
								label += " (unsaved)"
								if op.Kind == "Recycle" {
									blocked = true
								}
							}
							ui.Text(label).FontSize(12).Ellipsis().EllipsisTooltip(true)
						}
					}
				})
			})
		}
		if blocked {
			ui.Text("Finish saves, editing or debugging first. Save dirty files before recycling.").FontSize(12)
		}
	}, func() {
		if ui.Button("Cancel").Outline().Clicked() {
			d.open = false
		}
		if ui.Button("Confirm").Disabled(blocked).Clicked() {
			d.open = false
			request := *op
			ui.After(func() { w.performOperation(d.session, request) })
		}
	})
}

func (w *Workbench) performOperation(s *workspace.Session, op workspace.Operation) {
	if s == nil || s != w.folder.current || w.files.busy || w.saving() || w.files.batch != nil || w.doc.Composing() || w.debug.cancel != nil {
		return
	}
	root := s.Root()
	src := filepath.Join(root.Path(), op.From)
	dst := filepath.Join(root.Path(), op.To)
	op.To = filepath.FromSlash(op.To)
	for _, e := range w.entries {
		_, affected := under(src, e.doc.Path())
		_, collision := under(dst, e.doc.Path())
		if op.Kind == "Recycle" {
			if affected && e.doc.Dirty() {
				w.files.status = "Save changes first"
				return
			}
		} else if collision && !(op.Kind == "Move" && affected && strings.EqualFold(src, dst)) {
			w.files.status = "Destination already open"
			return
		}
	}
	w.stopWatch()
	w.runFile(op.Kind, func() fileResult {
		err := root.Apply(op)
		return fileResult{err: err, after: func() {
			if op.Source != nil {
				if op.Kind == "Recycle" {
					dst = ""
				}
				w.remapFiles(src, dst)
			}
			w.files.status = op.Kind + " complete"
			if op.Kind == "New file" {
				w.openTreePath(op.To, false)
			}
		}}
	})
}

func (w *Workbench) remapFiles(src, dst string) {
	w.search.stop()
	w.search.hits = nil
	var closed []*openDocument
	for _, e := range w.entries {
		if rel, ok := under(src, e.doc.Path()); ok {
			if dst == "" {
				closed = append(closed, e)
				continue
			}
			w.closeSource(e)
			e.doc.Relocate(filepath.Join(dst, rel))
			w.syncSource(e, nil)
		}
	}
	if len(closed) > 0 {
		w.removeDocuments(closed)
	}
	for i, path := range w.tabs.closed {
		if rel, ok := under(src, path); ok {
			w.tabs.closed[i] = ""
			if dst != "" {
				w.tabs.closed[i] = filepath.Join(dst, rel)
			}
		}
	}
	w.tabs.closed = slices.DeleteFunc(w.tabs.closed, func(p string) bool { return p == "" })
	for _, f := range w.points.files {
		if rel, ok := under(src, f.path); ok {
			w.points.put(breakpointFile{path: f.path})
			if dst != "" {
				f.path = filepath.Join(dst, rel)
				w.points.put(f)
			}
		}
	}
	for key, f := range w.points.saved {
		if rel, ok := under(src, f.path); ok {
			delete(w.points.saved, key)
			if dst != "" {
				f.path = filepath.Join(dst, rel)
				w.points.saved[sourceKey(f.path)] = f
			}
		}
	}
	w.activateBreakpoints()
	w.persistBreakpoints()
	w.draftsChanged()
}
