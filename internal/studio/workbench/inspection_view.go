package workbench

import (
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/dap"
)

func (w *Workbench) afterInspection(p *debugInspection, action func()) {
	generation := p.generation
	ui.After(func() {
		if w.debug.inspection == p && p.generation == generation && !w.debug.writeLocked() && p.session.IsPaused(p.stopID) {
			action()
		}
	})
}

func queryStatus[T any](q *pageQuery[T], empty string) {
	switch {
	case q.done != nil:
		empty = "Loading…"
	case q.err != nil:
		empty = q.err.Error()
	case q.truncated:
		empty = "Display limit reached."
	}
	if empty != "" {
		ui.Text(empty).FontSize(12).Muted().Ellipsis().EllipsisTooltip(true)
	}
}

func threadLabel(t dap.Thread) string {
	return fmt.Sprintf("Goroutine %d · %s", t.ID, t.Name)
}

func frameLabel(i int, frame dap.StackFrame) string {
	return fmt.Sprintf("#%d  %s · %s", i, frame.Name, frameLocation(frame))
}

func (w *Workbench) stackView(p *debugInspection) {
	if len(p.threads) == 0 {
		queryStatus(&p.threadQuery, "No threads.")
		return
	}
	if w.debug.writeLocked() {
		ui.Text(threadLabel(p.thread)).FontSize(12).Ellipsis()
	} else if ui.Select(&p.thread, p.threads, threadLabel).Label("Goroutine").XSmall().FillWidth().Height(22).ListMaxHeight(240).Changed() {
		w.afterInspection(p, func() {
			p.selectThread(p.thread)
			w.showFrame()
		})
	}
	ui.KeyInt(p.thread.ID)
	ui.Scroll().Grow(1).FillWidth().Children(func() {
		ui.Column().FillWidth().Children(func() {
			for i, frame := range p.frames {
				ui.KeyInt(i)
				row := ui.Button(frameLabel(i, frame)).Disabled(w.debug.writeLocked()).XSmall().FillWidth().TextStart().Tooltip(frame.Name + " · " + frame.Source.Path)
				if i == p.frameIndex {
					row.Secondary()
				} else {
					row.Ghost()
				}
				if row.Clicked() {
					w.afterInspection(p, func() {
						p.selectFrame(i)
						w.showFrame()
					})
				}
			}
			if p.stackQuery.next != 0 && p.stackQuery.done == nil && ui.Button("More frames").Ghost().XSmall().Clicked() {
				w.afterInspection(p, p.loadStack)
			}
			empty := ""
			if len(p.frames) == 0 {
				empty = "No stack frames."
			}
			queryStatus(&p.stackQuery, empty)
			queryStatus(&p.threadQuery, "")
		})
	})
}

func (w *Workbench) variablesView(p *debugInspection) {
	w.inspectionTabs(p)
	if w.debug.view == "Watch" {
		w.watchView(p)
		return
	}
	if p.frame() == nil {
		ui.Text("No frame selected.").FontSize(12).Muted()
		return
	}
	if w.debug.view == "Evaluate Expression" {
		w.evaluateView(p)
		return
	}
	ui.KeyInt(p.frame().ID)
	ui.Scroll().Grow(1).FillWidth().Children(func() {
		ui.Column().FillWidth().Children(func() {
			w.variableRows(p, p.scopes)
			empty := ""
			if len(p.scopes) == 0 {
				empty = "No scopes."
			}
			queryStatus(&p.scopeQuery, empty)
		})
	})
}

func variableLabel(node *variableNode) string {
	v := node.variable
	label := v.Name
	if node.depth != 0 {
		if v.Type != "" {
			label += ": " + v.Type
		}
		label += " = " + v.Value
	}
	return strings.ReplaceAll(strings.ReplaceAll(label, "\r", `\r`), "\n", `\n`)
}

func (w *Workbench) variableRows(p *debugInspection, nodes []*variableNode) {
	for i, node := range nodes {
		label := variableLabel(node)
		if node.variable.Ref == 0 {
			ui.KeyInt(i)
			ui.Row().FillWidth().Height(23).Items(ui.Center).Children(func() {
				ui.Text(label).Grow(1).FontSize(12).Mono().Ellipsis().EllipsisTooltip(true)
				if w.debug.state.Capabilities.SetVariable && node.parent > 0 && node.variable.Writable() && w.debug.view != "Watch" && w.debug.view != "Evaluate Expression" {
					if ui.Button("Set Value").Ghost().XSmall().Disabled(w.debug.writeLocked()).Clicked() {
						p.editing, p.newValue, p.setOpen = node, node.variable.Value, true
					}
				}
			})
			continue
		}
		ui.KeyInt(i)
		ui.Column().FillWidth().Children(func() {
			limited := node.depth >= maxVariableDepth || p.nodes >= maxVariableNodes && node.children == nil
			prefix := "▸ "
			if node.expanded {
				prefix = "▾ "
			}
			if limited {
				prefix = "… "
			}
			button := ui.Button(prefix + label).TextStart().XSmall().Ghost().FillWidth().Tooltip(label).Disabled(limited)
			if node.depth == 0 {
				button.Bold()
			}
			if button.Clicked() {
				w.afterInspection(p, func() {
					node.expanded = !node.expanded
					if node.expanded && node.children == nil {
						p.loadVariables(node)
					}
				})
			}
			if !node.expanded {
				return
			}
			ui.Column().FillWidth().PadLeft(12).Children(func() {
				w.variableRows(p, node.children)
				empty := ""
				if len(node.children) == 0 {
					empty = "Empty"
				}
				if node.query.next != 0 && node.query.done == nil {
					if p.nodes >= maxVariableNodes {
						empty = "Display limit reached."
					} else if ui.Button("More variables").XSmall().Ghost().Clicked() {
						w.afterInspection(p, func() { p.loadVariables(node) })
					}
				}
				queryStatus(&node.query, empty)
			})
		})
	}
}
