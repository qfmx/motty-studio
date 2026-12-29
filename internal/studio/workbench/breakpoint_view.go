package workbench

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/dap"
	"motty/internal/studio/delve"
	"motty/internal/studio/document"
)

type breakpointPanel struct {
	saveFailed                  bool
	afterFailure                func()
	visible                     bool
	query                       string
	clear, all                  bool
	key                         string
	edit                        bool
	id                          int
	line                        string
	kind, condition, logMessage string
	review                      bool
	invalid                     delve.InvalidSources
	leave                       bool
	navigate                    func()
}

func (w *Workbench) breakpointsButton() {
	if ui.Button("Breakpoints").XSmall().Outline().Clicked() {
		w.bpView.visible = true
	}
}

func (w *Workbench) sourceLabel(path string) string {
	if path == "" {
		return w.doc.Name() + " (unsaved)"
	}
	var root string
	if c := w.debug.config; c != nil {
		root = c.Root
		if root == "" {
			root = c.Dir
		}
	} else if s := w.folder.current; s != nil {
		root = s.Root().Path()
	}
	if root != "" {
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
			return rel
		}
	}
	return path
}

func (w *Workbench) breakpointsView() {
	v := &w.bpView
	ui.Column().Grow(1).PadX(12).PadY(3).Children(func() {
		ui.Row().Height(30).Gap(5).Items(ui.Center).Children(func() {
			if ui.Button("Back to Debug").XSmall().Outline().Clicked() {
				v.visible = false
			}
			ui.Text(fmt.Sprintf("Breakpoints (%d)", w.points.count)).FontSize(12).Bold()
			ui.TextField(&v.query, "Search breakpoints", "File or line").Grow(1).Height(26)
			w.breakpointGroupButtons("", true)
		})
		if err := w.bpDisk.err(); err != nil {
			ui.Row().Height(25).Gap(5).Items(ui.Center).Children(func() {
				ui.Text(err.Error()).Grow(1).FontSize(12).Ellipsis().EllipsisTooltip(true)
				if w.bpDisk.blocked == nil && ui.Button("Retry Save").XSmall().Disabled(w.files.busy).Clicked() {
					ui.After(w.persistBreakpoints)
				}
			})
		} else if w.bpDisk.file != nil {
			ui.Text("Workspace breakpoints are stored locally in plain text. Do not include secrets.").FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
		} else {
			ui.Text("In memory only. Open a folder or configure a debug scope to save breakpoints.").FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
		}
		query := strings.ToLower(strings.TrimSpace(v.query))
		ui.Scroll().Grow(1).FillWidth().Children(func() {
			ui.Column().FillWidth().Children(func() {
				found := false
				for _, key := range slices.Sorted(maps.Keys(w.points.files)) {
					f := w.points.files[key]
					name := w.sourceLabel(f.path)
					if w.bpDisk.file != nil && (f.path == "" || filepath.IsAbs(name) || !w.bpDisk.scope.contains(filepath.ToSlash(name))) {
						name += " (memory only)"
					}
					whole := strings.Contains(strings.ToLower(name), query)
					shown := false
					for _, p := range f.points {
						label := "Line " + strconv.Itoa(p.spec.Line)
						if !whole && !strings.Contains(strings.ToLower(label), query) {
							continue
						}
						if !shown {
							found, shown = true, true
							ui.Key("source:" + key)
							ui.Row().Height(27).Gap(5).Items(ui.Center).Children(func() {
								ui.Text(name).Grow(1).Bold().FontSize(12).Ellipsis().EllipsisTooltip(true)
								if f.stale && key == sourceKey(w.doc.Path()) && ui.Button("Confirm Lines").XSmall().Disabled(w.files.busy || w.doc.Dirty()).Clicked() {
									ui.After(func() { w.reviewFile(key) })
								}
								w.breakpointGroupButtons(key, false)
							})
						}
						ui.KeyInt(p.id)
						ui.Row().Height(26).Gap(5).Items(ui.Center).Children(func() {
							_, status := w.marker(f, p)
							if p.spec.Condition != "" {
								status += " · if " + p.spec.Condition
							}
							if p.spec.LogMessage != "" {
								status += " · Log: " + p.spec.LogMessage
							}
							if ui.Button(label).XSmall().Ghost().Disabled(w.files.busy).Tooltip(name).Clicked() {
								ui.After(func() { w.revealBreakpoint(f.path, p.spec.Line) })
							}
							ui.Text(status).Grow(1).FontSize(12).Ellipsis().EllipsisTooltip(true)
							toggle := "Disable"
							if p.disabled {
								toggle = "Enable"
							}
							if ui.Button(toggle).XSmall().Ghost().Disabled(w.files.busy).Clicked() {
								ui.After(func() { w.changePoints(key, false, p.id, toggle, 0) })
							}
							if ui.Button("Edit").XSmall().Ghost().Disabled(w.files.busy).Clicked() {
								v.openEditor(key, p)
							}
							if ui.Button("Remove").XSmall().Ghost().Disabled(w.files.busy).Clicked() {
								ui.After(func() { w.changePoints(key, false, p.id, "Remove", 0) })
							}
						})
					}
				}
				if !found {
					ui.Text("No matching breakpoints. Click the gutter to add one.").Muted().FontSize(12)
				}
			})
		})
	})
}

func (w *Workbench) breakpointGroupButtons(key string, all bool) {
	suffix := " File"
	if all {
		suffix = " All"
	}
	for _, action := range []string{"Enable", "Disable", "Clear"} {
		if ui.Button(action + suffix).XSmall().Outline().Disabled(w.files.busy || w.points.count == 0).Clicked() {
			if action == "Clear" {
				w.bpView.clear, w.bpView.all, w.bpView.key = true, all, key
			} else {
				ui.After(func() { w.changePoints(key, all, 0, action, 0) })
			}
		}
	}
}

func (w *Workbench) breakpointDialogs() {
	v := &w.bpView
	if v.saveFailed {
		ui.Modal(&v.saveFailed, "Breakpoints not saved", ui.ModalSpec{Description: "Stay to keep your changes or leave without saving these breakpoints."}, func() {
			if err := w.bpDisk.err(); err != nil {
				ui.Paragraph(err.Error(), 5)
			}
		}, func() {
			if ui.Button("Stay").Outline().Clicked() {
				v.saveFailed = false
				w.active, w.layout.ToolsHidden, v.visible = toolWithID("debug"), false, true
			}
			if ui.Button("Leave Without Saving").Danger().Clicked() {
				v.saveFailed = false
				ui.After(v.afterFailure)
			}
		})
	}
	if !v.saveFailed {
		v.afterFailure = nil
	}
	if v.clear {
		target := w.sourceLabel(w.points.files[v.key].path)
		if v.all {
			target = "all workspace files, including hidden results"
		}
		ui.Modal(&v.clear, "Clear breakpoints?", ui.ModalSpec{Description: "Remove breakpoints from " + target + "?"}, nil, func() {
			if ui.Button("Cancel").Outline().Clicked() {
				v.clear = false
			}
			if ui.Button("Remove Breakpoints").Danger().Clicked() {
				v.clear = false
				ui.After(func() { w.changePoints(v.key, v.all, 0, "Remove", 0) })
			}
		})
	}
	if v.edit {
		f := w.points.files[v.key]
		path := f.path
		limit := f.stamp.Lines()
		if v.key == sourceKey(w.doc.Path()) {
			path = w.doc.Path()
			limit = text.LineCount(w.doc.Text())
		}
		ui.Modal(&v.edit, "Edit breakpoint", ui.ModalSpec{Description: w.sourceLabel(path)}, func() {
			ui.Select(&v.kind, []string{"Pause", "Log"}, func(s string) string { return s }).Label("Breakpoint action").FillWidth()
			ui.TextField(&v.condition, "Condition", "Condition (optional)").FillWidth()
			if v.kind == "Log" {
				ui.TextField(&v.logMessage, "Log message", "sum({a}, {b}) = {a+b}").FillWidth()
			}
			ui.TextField(&v.line, "Source line", "Line number").FillWidth()
			ui.Text(fmt.Sprintf("Choose an unoccupied line from 1 to %d.", limit)).FontSize(12)
		}, func() {
			n, err := strconv.Atoi(strings.TrimSpace(v.line))
			valid := err == nil && n >= 1 && n <= limit && !slices.ContainsFunc(f.points, func(p point) bool { return p.id != v.id && p.spec.Line == n })
			if ui.Button("Cancel").Outline().Clicked() {
				v.edit = false
			}
			spec := dap.SourceBreakpoint{Line: n, Condition: strings.TrimSpace(v.condition)}
			if v.kind == "Log" {
				spec.LogMessage = v.logMessage
				valid = valid && strings.TrimSpace(v.logMessage) != ""
			}
			if ui.Button("Apply Line").Disabled(!valid || w.files.busy).Clicked() {
				v.edit = false
				ui.After(func() { w.applyBreakpoint(v.key, v.id, spec) })
			}
		})
	}
	if v.leave {
		verb := "Stop"
		if w.debug.target.PID != 0 {
			verb = "Detach"
		}
		ui.Modal(&v.leave, verb+" debugging to open this document?", ui.ModalSpec{Description: "The document is outside the selected source scope or changed since launch."}, nil, func() {
			if ui.Button("Cancel").Outline().Clicked() {
				v.leave = false
			}
			if ui.Button(verb + " and Open").Clicked() {
				v.leave = false
				ui.After(v.navigate)
			}
		})
	}
	if !v.leave {
		v.navigate = nil
	}
	if v.review {
		ui.Modal(&v.review, "Review breakpoints", ui.ModalSpec{Description: "These files cannot be used. Skip their breakpoints for this session only?"}, func() {
			ui.Scroll().FillWidth().Height(130).Children(func() {
				ui.Column().FillWidth().Children(func() {
					for _, path := range slices.Sorted(maps.Keys(v.invalid)) {
						ui.Text(w.sourceLabel(path) + ": " + v.invalid[path]).FontSize(12).Ellipsis().EllipsisTooltip(true)
					}
				})
			})
		}, func() {
			if ui.Button("Cancel").Outline().Clicked() {
				v.review = false
				v.visible = true
			}
			if ui.Button("Skip and Start").Disabled(!w.canDebug()).Clicked() {
				invalid := v.invalid
				v.review = false
				ui.After(func() { w.launchDebug(invalid) })
			}
		})
	}
}

func (w *Workbench) revealBreakpoint(path string, line int) {
	if w.files.busy || w.files.batch != nil || line < 1 {
		return
	}
	if sameFilePath(w.doc.Path(), path) {
		source, ok := w.doc.SourceSnapshot()
		if ok && line <= text.LineCount(source.Value) && w.doc.RevealSource(source, text.OffsetAt(source.Value, text.Position{Line: line - 1})) {
			w.focusNext = editorPane
		}
		return
	}
	w.runFile("Opening source", func() fileResult {
		// A stored path (or a stack frame) is not authority to follow a new link.
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return fileResult{err: err}
		}
		if !sameFilePath(real, path) {
			return fileResult{err: errors.New("source path changed")}
		}
		opened, err := document.Open(real)
		if err != nil {
			return fileResult{err: err}
		}
		if !sameFilePath(opened.Version.Path(), path) {
			return fileResult{err: document.ErrConflict}
		}
		offset := text.OffsetAt(opened.Value, text.Position{Line: min(line, text.LineCount(opened.Value)) - 1})
		return fileResult{opened: &opened, offset: offset}
	})
}

func (v *breakpointPanel) openEditor(key string, p point) {
	v.key, v.id, v.line, v.edit = key, p.id, strconv.Itoa(p.spec.Line), true
	v.kind, v.condition, v.logMessage = "Pause", p.spec.Condition, p.spec.LogMessage
	if v.logMessage != "" {
		v.kind = "Log"
	}
}

func (w *Workbench) editGutterBreakpoint(line int) {
	if w.files.busy {
		return
	}
	key := sourceKey(w.doc.Path())
	f := w.points.files[key]
	target := point{spec: dap.SourceBreakpoint{Line: line}}
	for _, p := range f.points {
		if p.spec.Line == line {
			target = p
			break
		}
		if marker, _ := w.marker(f, p); marker.BoundLine == line {
			target = p
		}
	}
	w.bpView.openEditor(key, target)
}
