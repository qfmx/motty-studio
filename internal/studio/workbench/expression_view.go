package workbench

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/dap"
)

func (w *Workbench) inspectionTabs(p *debugInspection) {
	ui.Row().Height(25).Gap(4).Items(ui.Center).Children(func() {
		for _, label := range []string{"Variables", "Watch", "Evaluate Expression"} {
			btn := ui.Button(label).XSmall().Disabled(w.debug.writeLocked())
			if w.debug.view == label || label == "Variables" && w.debug.view == "" {
				btn.Secondary()
			} else {
				btn.Ghost()
			}
			if btn.Clicked() {
				w.debug.view = label
				if label == "Evaluate Expression" {
					if selection := strings.TrimSpace(w.doc.SelectedSource()); selection != "" {
						p.expression = selection
					}
				}
			}
		}
	})
}

func (w *Workbench) evaluationRow(p *debugInspection, id int) {
	e := p.results[id]
	switch {
	case e == nil || e.job.done != nil:
		ui.Text("Evaluating…").FontSize(12).Muted()
	case e.err != nil:
		ui.Text(e.expression + ": " + e.err.Error()).FontSize(12).Ellipsis().EllipsisTooltip(true)
	case e.root != nil:
		w.variableRows(p, []*variableNode{e.root})
	}
}

func (w *Workbench) evaluateView(p *debugInspection) {
	ui.Text(fmt.Sprintf("Goroutine %d · %s", p.thread.ID, frameLabel(p.frameIndex, *p.frame()))).FontSize(11).Ellipsis().EllipsisTooltip(true)
	ui.Row().Height(28).Items(ui.Center).Gap(3).Children(func() {
		ui.TextField(&p.expression, "Expression", "Go value expression").Grow(1).Height(24)
		expr := strings.TrimSpace(p.expression)
		if ui.Button("Evaluate").XSmall().Disabled(expr == "" || w.debug.writeLocked()).Clicked() {
			w.afterInspection(p, func() { p.evaluate(watch{expression: expr}) })
		}
		if ui.Button("Add to Watch").XSmall().Disabled(len(w.watches.entries) >= maxWatches || dap.ValidateExpression(expr) != nil).Clicked() {
			w.afterInspection(p, func() { w.watches.save(0, expr); w.watchChanged(); w.debug.view = "Watch" })
		}
	})
	if e := p.results[0]; e != nil {
		ui.Scroll().Grow(1).FillWidth().Children(func() {
			ui.Column().FillWidth().Children(func() {
				w.evaluationRow(p, 0)
				if e.root != nil && ui.Button("Copy Value").XSmall().Ghost().Clicked() {
					if err := app.SetClipboardText(e.root.variable.Value); err != nil {
						w.debug.message = err.Error()
					}
				}
			})
		})
	}
}

func (w *Workbench) watchView(p *debugInspection) {
	l := &w.watches
	ui.Row().Height(25).Gap(4).Items(ui.Center).Children(func() {
		if ui.Button("Add Watch").XSmall().Disabled(len(l.entries) >= maxWatches).Clicked() {
			l.open, l.editID, l.input = true, 0, ""
		}
		if ui.Button("Refresh").XSmall().Outline().Disabled(p.frame() == nil || w.debug.writeLocked()).Clicked() {
			w.afterInspection(p, func() {
				for _, item := range l.entries {
					p.dropResult(item.id)
				}
				w.watchChanged()
			})
		}
	})
	ui.Scroll().Grow(1).FillWidth().Children(func() {
		ui.Column().FillWidth().Children(func() {
			for i, item := range l.entries {
				ui.KeyInt(item.id)
				ui.Column().FillWidth().Children(func() {
					ui.Row().Height(24).Items(ui.Center).Children(func() {
						ui.Text(item.expression).Grow(1).Mono().FontSize(12).Ellipsis().EllipsisTooltip(true)
						if ui.Button("Edit").XSmall().Ghost().Clicked() {
							l.open, l.editID, l.input = true, item.id, item.expression
						}
						toggle := "Disable"
						if item.disabled {
							toggle = "Enable"
						}
						if ui.Button(toggle).XSmall().Ghost().Clicked() {
							ui.After(func() { l.entries[i].disabled = !item.disabled; l.entries[i].revision++; w.watchChanged() })
						}
						if ui.Button("Remove").XSmall().Ghost().Clicked() {
							ui.After(func() { l.entries = slices.Delete(l.entries, i, i+1); w.watchChanged() })
						}
					})
					if !item.disabled && p.frame() != nil {
						w.evaluationRow(p, item.id)
					}
				})
			}
		})
	})
}

func (w *Workbench) expressionDialogs() {
	l := &w.watches
	if l.open {
		ui.Modal(&l.open, "Watch expression", ui.ModalSpec{Description: "Re-evaluate on each paused frame. Kept in this workspace until closed."}, func() {
			ui.TextField(&l.input, "Watch input", "Go value expression").FillWidth()
			if err := dap.ValidateExpression(l.input); l.input != "" && err != nil {
				ui.Paragraph(err.Error(), 3)
			}
		}, func() {
			if ui.Button("Cancel").Outline().Clicked() {
				l.open = false
			}
			expr := strings.TrimSpace(l.input)
			if ui.Button("Save Watch").Disabled(dap.ValidateExpression(expr) != nil).Clicked() {
				l.open = false
				ui.After(func() { l.save(l.editID, expr); w.watchChanged() })
			}
		})
	}
	p := w.debug.inspection
	if p == nil || !p.setOpen || p.editing == nil {
		return
	}
	node := p.editing
	ui.Modal(&p.setOpen, "Set Value", ui.ModalSpec{Description: "This changes the running program. Enter a literal of the same type. Register copies may retain the old value."}, func() {
		ui.Text(variableLabel(node)).Mono().Ellipsis().EllipsisTooltip(true)
		ui.TextField(&p.newValue, "New value", node.variable.Type).FillWidth()
	}, func() {
		if ui.Button("Cancel").Outline().Clicked() {
			p.setOpen = false
		}
		value := strings.TrimSpace(p.newValue)
		if ui.Button("Apply Value").Danger().Disabled(!node.variable.ValidLiteral(value) || w.debug.writeLocked() || !w.debug.state.Capabilities.SetVariable).Clicked() {
			p.setOpen = false
			w.afterInspection(p, func() { w.setValue(p, node, value) })
		}
	})
}
