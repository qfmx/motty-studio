package workbench

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/editor"
)

// Keep only the list layout between frames. A closed tab and its diagnostics
// must not be retained by a second, independently mutable problems model.
type problemGroup struct {
	entry *openDocument
	title string
	first int
	items []editor.Problem
}

func (w *Workbench) problemsView() {
	doc := w.doc
	var groups []problemGroup
	count := 0
	titles := w.tabTitles()
	for i, e := range w.entries {
		if items := e.doc.Problems(); len(items) > 0 {
			groups = append(groups, problemGroup{e, titles[i].label, count, items})
			count += len(items)
		}
	}
	ui.Row().Height(28).Items(ui.Center).Gap(8).Children(func() {
		ui.Text(fmt.Sprintf("%d problems · %d files", count, len(groups))).FontSize(13).Bold()
		if doc.IsGo() {
			if ui.Button("Check Go syntax").Small().Outline().Disabled(w.files.busy || !doc.CanCheckGoSyntax()).
				Tooltip("Local syntax check for Go files up to 128 KiB; does not run gopls").Clicked() {
				ui.After(func() { doc.CheckGoSyntax() })
			}
		}
	})
	if count == 0 {
		ui.Text("No diagnostics to display.").FontSize(12).Muted()
		return
	}
	ui.List(&w.problemList, count, func(row ui.ListRow) {
		for _, g := range groups {
			if row.Index >= g.first+len(g.items) {
				continue
			}
			e, p := g.entry, g.items[row.Index-g.first]
			row.Element.Height(28).Items(ui.Center).Gap(8).Children(func() {
				ui.Text(g.title).WidthPercent(25).FontSize(12).Muted().Ellipsis().EllipsisTooltip(true)
				severity := p.Severity.String()
				if p.Source != "" {
					severity += " (" + p.Source + ")"
				}
				label := fmt.Sprintf("%s · %d:%d · %s", severity, p.Line, p.Column, strings.Join(strings.Fields(p.Message), " "))
				ui.KeyInt(e.docID)
				if ui.Button(label).Small().Ghost().Grow(1).MinWidth(0).Disabled(w.files.busy || w.files.batch != nil).Tooltip(e.label() + " · " + label).Clicked() {
					ui.After(func() { w.revealProblem(e, p) })
				}
			})
			return
		}
	}).Grow(1).Basis(0).MinHeight(0).FillWidth().Scrollbars().Label("Workspace problems")
}

func (w *Workbench) revealProblem(e *openDocument, p editor.Problem) {
	w.cancelOpen()
	w.switchDebugSource(e.doc.Path(), e.doc.DiskStamp(), func() {
		w.activate(e)
		if e.doc.RevealProblem(p) {
			w.focusNext = editorPane
		}
	})
}
