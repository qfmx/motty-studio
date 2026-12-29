package workbench

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/keymap"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/dap"
	"motty/internal/workbench/icons"
)

const (
	debugStartAction dap.Command = "launch"
	debugStopAction  dap.Command = "disconnect"
)

var debugActions = []struct {
	command dap.Command
	label   string
	mods    gfx.Modifiers
	key     string
}{
	{debugStartAction, "Start Debugging", ui.Shift, "f9"},
	{dap.Continue, "Continue", 0, "f9"},
	{dap.Pause, "Pause", 0, ""},
	{dap.Next, "Step Over", 0, "f8"},
	{dap.StepIn, "Step Into", 0, "f7"},
	{dap.StepOut, "Step Out", ui.Shift, "f8"},
	{debugStopAction, "Stop", ui.Primary, "f2"},
}

func (w *Workbench) debugEnabled(command dap.Command) bool {
	switch command {
	case debugStartAction:
		return w.canDebug()
	case debugStopAction:
		return w.debug.cancel != nil && (!w.debug.stopping || w.debug.state.DetachUnknown)
	default:
		return w.debug.canControl(command)
	}
}

func (w *Workbench) runDebugAction(command dap.Command) {
	switch command {
	case debugStartAction:
		w.startDebug()
	case debugStopAction:
		if w.debug.state.DetachUnknown && w.debug.session != nil {
			w.debug.session.RetryDetach()
			return
		}
		w.stopDebug()
	default:
		w.debugControl(command)
	}
}

func (w *Workbench) debugShortcuts() {
	if w.debug.config == nil {
		return
	}
	for _, action := range debugActions {
		if action.key != "" && ui.Shortcut(action.mods, action.key) && w.debugEnabled(action.command) {
			ui.After(func() { w.runDebugAction(action.command) })
		}
	}
}

// Viva leaves unmodified and Shift-only chords to the focused text control.
func (w *Workbench) debugKey(event gfx.KeyEvent) bool {
	for _, action := range debugActions {
		chord, ok := keymap.Parse(action.mods, action.key)
		if ok && event.Key == chord.Key && event.Modifiers == action.mods && w.debugEnabled(action.command) {
			w.runDebugAction(action.command)
			return true
		}
	}
	return false
}

func (w *Workbench) debugStatus() string {
	d := &w.debug
	switch {
	case d.state.DetachUnknown:
		return "Detach status unknown. Retry detach."
	case d.stopping && d.target.PID != 0:
		return "Detaching…"
	case d.stopping:
		return "Stopping…"
	case d.starting != nil:
		return "Starting Delve…"
	case d.writeUnknown:
		return "Write outcome unknown. Start a new session before editing values."
	case d.write.done != nil:
		return "Setting variable…"
	case d.state.Failure != "":
		return d.state.Failure
	case d.message != "":
		return d.message
	case d.control.done != nil && d.state.Stop != nil:
		return "Resuming…"
	case d.state.Stop != nil:
		status := "Paused: " + d.state.Stop.Reason
		if f := d.inspection.frame(); f != nil {
			if f.Source.Path != "" {
				status += fmt.Sprintf(" · %s:%d", w.sourceLabel(filepath.Clean(f.Source.Path)), f.Line)
			} else {
				status += " · " + frameLocation(*f)
			}
		}
		return status
	case d.state.HasExitCode:
		return fmt.Sprintf("Exited with code %d", d.state.ExitCode)
	case d.session != nil:
		return "Delve: " + string(d.state.Phase)
	case !d.config.CanDebug(w.doc.Path()):
		if d.config.Root != "" {
			return "Open a Go file in the selected source tree."
		}
		return "Open a Go file in the selected package."
	case w.doc.Dirty():
		return "Save changes before debugging."
	case d.state.Phase == dap.Ended:
		return "Stopped"
	default:
		return "Ready to debug this Go package."
	}
}

func (w *Workbench) debugView() {
	d := &w.debug
	ui.Column().Grow(1).PadX(14).PadY(4).Children(func() {
		ui.Row().Height(32).Gap(6).Items(ui.Center).Children(func() {
			for _, action := range debugActions {
				if (action.command == debugStartAction) != (d.cancel == nil) {
					continue
				}
				if d.target.PID != 0 && action.command == debugStopAction {
					action.label = "Detach"
					if d.state.DetachUnknown {
						action.label = "Retry Detach"
					}
				}
				ui.Key(action.label)
				button := ui.Button(action.label).Small().Ghost().Disabled(!w.debugEnabled(action.command))
				switch action.command {
				case debugStartAction:
					button = button.Icon(icons.Bug).Color(ui.PageTheme().Success)
				case debugStopAction:
					button = button.Icon(icons.CircleStop).Color(ui.PageTheme().Danger)
				case dap.Continue:
					button = button.Icon(icons.Play).Color(ui.PageTheme().Success)
				case dap.Pause:
					button = button.Icon(icons.Pause)
				case dap.StepIn:
					button = button.Icon(icons.ArrowDown)
				case dap.StepOut:
					button = button.Icon(icons.ArrowUp)
				case dap.Next:
					button = button.Icon(icons.ArrowRight)
				}
				if ui.PageBounds().Width < 1200 && d.cancel != nil {
					button = button.IconOnly().Size(26, 26).Tooltip(action.label)
				}
				if chord, ok := keymap.Parse(action.mods, action.key); ok {
					button.Tooltip(action.label + "  " + chord.Label())
				}
				if button.Clicked() {
					ui.After(func() { w.runDebugAction(action.command) })
				}
			}
			if d.cancel == nil {
				w.attachButton()
			}
			w.breakpointsButton()
			if f := d.inspection.frame(); f != nil && f.Source.SourceReference == 0 && f.Line > 0 && d.config.CanDebug(filepath.Clean(f.Source.Path)) && !sameFilePath(filepath.Clean(f.Source.Path), w.doc.Path()) {
				if ui.Button("Open Source").XSmall().Outline().Disabled(w.files.busy).Tooltip(f.Source.Path).Clicked() {
					ui.After(func() { w.revealBreakpoint(filepath.Clean(f.Source.Path), f.Line) })
				}
			}
			status := w.debugStatus()
			if d.target.PID != 0 {
				status = "Attached · " + processLabel(d.target) + " · " + status
			}
			ui.Text(status).Grow(1).FontSize(12).Bold().Ellipsis().EllipsisTooltip(true)
		})
		if p := d.inspection; p != nil && p.session.IsPaused(p.stopID) {
			ui.KeyInt(int(p.stopID))
			ui.Row().Grow(1).Gap(8).Children(func() {
				ui.Column().WidthPercent(33).Clip().Children(func() { w.stackView(p) })
				ui.Row().Width(1).Background(ui.PageTheme().Border)
				ui.Column().Grow(1).Clip().Children(func() { w.variablesView(p) })
				ui.Row().Width(1).Background(ui.PageTheme().Border)
				ui.Column().WidthPercent(24).Clip().Children(func() {
					ui.Text("Console").Bold().FontSize(12)
					w.debugConsole()
				})
			})
			return
		}
		if ui.Button("Watch").XSmall().Outline().Clicked() {
			if d.view == "Watch" {
				d.view = ""
			} else {
				d.view = "Watch"
			}
		}
		if d.view == "Watch" {
			w.watchView(nil)
			return
		}
		target := "Go package: " + d.config.Dir
		if d.config.Root != "" {
			target += "   ·   Sources: " + d.config.Root
		}
		ui.Text(target + "   ·   Delve: " + d.config.Command).FontSize(12).Muted().Ellipsis().EllipsisTooltip(true)
		w.debugConsole()
	})
}

func frameLocation(f dap.StackFrame) string {
	name := f.Source.Name
	if f.Source.Path != "" {
		name = filepath.Base(f.Source.Path)
	}
	if name == "" {
		return "no source"
	}
	return fmt.Sprintf("%s:%d", name, f.Line)
}

func (w *Workbench) debugConsole() {
	d := &w.debug
	ui.Scroll().Grow(1).FillWidth().Children(func() {
		ui.Column().FillWidth().Children(func() {
			if d.state.Configured && d.session != nil && !d.changed && d.update.done == nil {
				for _, bp := range d.state.Breakpoints {
					if !bp.Verified {
						ui.Text(fmt.Sprintf("Unbound breakpoint at %s:%d: %s", bp.RequestedPath, bp.RequestedLine, bp.Message)).FontSize(12).Ellipsis().EllipsisTooltip(true)
					}
				}
			}
			for _, out := range d.state.Output {
				line := strings.TrimRight(out.Text, "\r\n")
				if out.Path != "" && out.Line > 0 {
					line = fmt.Sprintf("%s:%d · %s", w.sourceLabel(filepath.Clean(out.Path)), out.Line, line)
				}
				ui.Text(line).FontSize(12).Ellipsis().EllipsisTooltip(true)
			}
		})
	})
}
