package workbench

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"
)

func (w *Workbench) problemsView() {
	doc := w.doc
	problems := doc.Problems()
	ui.Row().Height(28).Items(ui.Center).Gap(8).Children(func() {
		ui.Text(fmt.Sprintf("%d problems", len(problems))).FontSize(13).Bold()
		if doc.IsGo() {
			if ui.Button("Check Go syntax").Small().Outline().Disabled(w.files.busy || !doc.CanCheckGoSyntax()).
				Tooltip("Local syntax check for Go files up to 128 KiB; does not run gopls").Clicked() {
				ui.After(func() { doc.CheckGoSyntax() })
			}
		}
	})
	if len(problems) == 0 {
		ui.Text("No diagnostics to display.").FontSize(12).Muted()
		return
	}
	ui.KeyInt(w.docID)
	ui.Scroll().Grow(1).FillWidth().Children(func() {
		ui.Column().FillWidth().Children(func() {
			for i, problem := range problems {
				ui.KeyInt(i)
				message := strings.Join(strings.Fields(problem.Message), " ")
				severity := problem.Severity.String()
				if problem.Source != "" {
					severity += " (" + problem.Source + ")"
				}
				label := fmt.Sprintf("%s · %d:%d · %s", severity, problem.Line, problem.Column, message)
				if ui.Button(label).Small().Ghost().FillWidth().Disabled(w.files.busy).Tooltip(label).Clicked() {
					ui.After(func() {
						if w.doc == doc && doc.RevealProblem(problem) {
							w.focusNext = editorPane
						}
					})
				}
			}
		})
	})
}
