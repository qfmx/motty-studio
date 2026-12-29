package workbench

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/delve"
)

type processReply struct {
	rows []delve.Process
	err  error
}
type processPicker struct {
	open, confirm bool
	filter        string
	target        delve.Process
	job           windowJob[processReply]
	result        processReply
}

func processLabel(target delve.Process) string {
	return fmt.Sprintf("%s · PID %d", filepath.Base(target.Path), target.PID)
}

// Do not destroy a window or switch out the debug state before the user can
// retry an unconfirmed detach.
func (w *Workbench) detachBefore(after func()) bool {
	d := &w.debug
	if d.target.PID == 0 {
		return false
	}
	d.afterDetach = after
	w.active, w.layout.ToolsHidden, w.bpView.visible = toolWithID("debug"), false, false
	w.stopDebug()
	return true
}

func (w *Workbench) attachButton() {
	reason := delve.AttachBlocker()
	if ui.Button("Attach to Process…").XSmall().Outline().Disabled(reason != "" || !w.canDebug()).Tooltip(reason).Clicked() {
		w.debug.picker.open = true
		w.refreshProcesses()
	}
}

func (w *Workbench) refreshProcesses() {
	if !w.canDebug() || delve.AttachBlocker() != "" {
		return
	}
	picker, cfg := &w.debug.picker, *w.debug.config
	picker.result = processReply{}
	pid, _ := strconv.ParseUint(strings.TrimSpace(picker.filter), 10, 32)
	startWindowJob(&picker.job, w.files.wake, func(ctx context.Context) processReply {
		rows, err := cfg.Processes(ctx, uint32(pid))
		return processReply{rows, err}
	})
}

func (w *Workbench) attachDialogs() {
	p := &w.debug.picker
	if p.open {
		ui.Modal(&p.open, "Attach to Process…", ui.ModalSpec{Description: "Local Go processes owned by this user. Enter a PID and refresh to look it up."}, func() {
			ui.TextField(&p.filter, "Process filter", "Name or PID").FillWidth()
			if p.job.done != nil {
				ui.Text("Checking processes…")
			}
			if p.result.err != nil {
				ui.Paragraph(p.result.err.Error(), 3)
			}
			filter := strings.ToLower(strings.TrimSpace(p.filter))
			ui.Scroll().Height(180).FillWidth().Children(func() {
				ui.Column().FillWidth().Children(func() {
					for _, target := range p.result.rows {
						label := processLabel(target)
						if !strings.Contains(strings.ToLower(label), filter) {
							continue
						}
						ui.KeyInt(int(target.PID))
						ui.Column().FillWidth().Children(func() {
							if ui.Button(label).Small().Ghost().Clicked() {
								p.target, p.open, p.confirm = target, false, true
							}
							ui.Text(target.Started.Local().Format("2006-01-02 15:04:05") + " · " + target.Path).FontSize(11).Ellipsis().EllipsisTooltip(true)
						})
					}
				})
			})
		}, func() {
			if ui.Button("Cancel").Outline().Clicked() {
				p.open = false
			}
			if ui.Button("Refresh").Clicked() {
				w.refreshProcesses()
			}
		})
		if !p.open {
			p.job.stop()
			p.result = processReply{}
		}
		return
	}
	if p.confirm && w.debug.config != nil {
		root := w.debug.config.Root
		if root == "" {
			root = w.debug.config.Dir
		}
		ui.Modal(&p.confirm, "Attach to "+processLabel(p.target)+"?", ui.ModalSpec{Description: "This pauses the target. Source files may not match its binary."}, func() {
			ui.Paragraph(p.target.Path+" · "+p.target.Started.Local().String(), 4)
			ui.Paragraph("Source scope: "+root, 3)
		}, func() {
			if ui.Button("Cancel").Outline().Clicked() {
				p.confirm = false
			}
			if ui.Button("Attach").Disabled(!w.canDebug() || delve.AttachBlocker() != "").Clicked() {
				p.confirm = false
				target := p.target
				ui.After(func() { w.startSession(nil, target) })
			}
		})
	}
}
