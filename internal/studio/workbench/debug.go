package workbench

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"motty/internal/studio/dap"
	"motty/internal/studio/delve"
	"motty/internal/studio/editor"
)

type debugStart struct {
	session *dap.Session
	err     error
}

type debugState struct {
	config   *delve.Config
	cancel   context.CancelFunc
	starting <-chan debugStart
	session  *dap.Session
	stopping bool
	state    dap.Snapshot
	message  string

	lines      []int
	changed    bool
	update     windowJob[error]
	control    windowJob[error]
	inspection *debugInspection
}

// ConfigureDelve installs the explicit launch target before opening the window.
func (w *Workbench) ConfigureDelve(config delve.Config) {
	w.debug.config = &config
	w.observeSource()
}

func (w *Workbench) canDebug() bool {
	d := &w.debug
	return d.config != nil && d.cancel == nil && !w.files.busy && !w.files.confirm && !w.files.conflict && !w.files.comparing &&
		d.config.CanDebug(w.doc.Path()) && !w.doc.Dirty()
}

func (w *Workbench) breakpointLines() []int {
	points := w.doc.Breakpoints()
	lines := make([]int, len(points))
	for i, bp := range points {
		lines[i] = bp.Line
	}
	return lines
}

func (w *Workbench) startDebug() {
	if !w.canDebug() {
		return
	}
	draft, ok := w.doc.Snapshot()
	if !ok {
		return
	}
	w.active, w.layout.ToolsHidden = toolWithID("debug"), false
	w.doc.DismissCompletion()
	w.doc.SetExecutionLine(0)
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan debugStart, 1)
	config, lines, wake := w.debug.config, w.breakpointLines(), w.files.wake
	w.debug = debugState{config: config, cancel: cancel, starting: ready, lines: lines}
	go func() {
		session, err := config.Start(ctx, draft.Base, lines, wake)
		ready <- debugStart{session, err}
		wake()
	}()
}

func (w *Workbench) debugSourceChanged() {
	if w.debug.cancel == nil || w.debug.stopping {
		return
	}
	if _, committed := w.doc.SourceSnapshot(); !committed {
		return
	}
	if w.doc.Dirty() {
		w.stopDebug()
		w.debug.message = "Source changed. Save and start a new session."
	} else {
		w.files.wake() // a canceled preedit may have deferred the paused marker
	}
}

func (w *Workbench) stopDebug() {
	d := &w.debug
	if d.cancel == nil || d.stopping {
		return
	}
	d.stopping = true
	d.cancel()
	d.update.stop()
	d.control.stop()
	w.clearInspection()
	for _, bp := range w.doc.Breakpoints() {
		w.doc.SetBreakpointState(bp.Line, editor.BreakpointPending)
	}
}

// CloseDebugger runs after the window loop. A launch still connecting must be
// canceled and joined even when its first wake never reached the window.
func (w *Workbench) CloseDebugger() {
	w.stopDebug()
	d := &w.debug
	if d.starting != nil {
		d.session = (<-d.starting).session
		d.starting = nil
	}
	if d.session != nil {
		<-d.session.Done()
		d.state = d.session.Snapshot()
	}
	d.session, d.cancel, d.stopping = nil, nil, false
}

func (w *Workbench) debugBreakpointsChanged() {
	d := &w.debug
	if d.cancel != nil && !d.stopping {
		d.changed = true
		w.files.wake()
	}
}

func (d *debugState) canControl(command dap.Command) bool {
	if d.session == nil || d.stopping || !d.state.Configured || d.control.done != nil || d.changed || d.update.done != nil {
		return false
	}
	if command == dap.Pause {
		return d.state.Phase == dap.Running
	}
	if d.state.Phase != dap.Paused || d.state.Stop == nil {
		return false
	}
	return command == dap.Continue || d.state.Stop.HasThread || d.inspection != nil && len(d.inspection.threads) > 0
}

func (w *Workbench) debugControl(command dap.Command) {
	d := &w.debug
	if !d.canControl(command) {
		return
	}
	session, stop := d.session, d.state.Stop
	thread := 0
	if stop != nil {
		thread = stop.ThreadID
		if p := d.inspection; p != nil && p.thread.Name != "" {
			thread = p.thread.ID
		}
		w.clearInspection()
	}
	d.message = ""
	startWindowJob(&d.control, w.files.wake, func(ctx context.Context) error {
		if stop == nil {
			return session.Control(ctx, command, 0)
		}
		return session.ControlAt(ctx, command, thread, stop.ID)
	})
}

func (w *Workbench) wakeDebug() {
	d := &w.debug
	if d.cancel == nil {
		return
	}
	if d.starting != nil {
		select {
		case result := <-d.starting:
			d.starting, d.session = nil, result.session
			if result.err != nil {
				d.state.Phase = dap.Ended
				if !d.stopping {
					d.state.Phase, d.state.Failure = dap.Failed, result.err.Error()
				}
			}
		default:
			return
		}
	}
	updateErr, updated := d.update.poll()
	if updated && updateErr != nil && !errors.Is(updateErr, dap.ErrClosed) {
		// The program might otherwise continue with a removed breakpoint.
		d.message = updateErr.Error()
		w.stopDebug()
	}
	if err, ok := d.control.poll(); ok && err != nil && !errors.Is(err, dap.ErrStaleStop) && !errors.Is(err, dap.ErrClosed) {
		d.message = err.Error()
	}
	previous := d.state
	if d.session != nil {
		d.state = d.session.Snapshot()
	}
	switch d.state.Phase {
	case dap.Ended, dap.Failed:
		w.stopDebug()
		d.session, d.cancel, d.stopping = nil, nil, false
		return
	case dap.Ending:
		w.stopDebug()
		return
	}
	if d.stopping || !d.state.Configured {
		return
	}
	if d.update.done == nil && (updated || d.changed || !previous.Configured || !slices.Equal(previous.Breakpoints, d.state.Breakpoints)) {
		w.syncBreakpoints()
	}
	w.syncInspection()
}

func (w *Workbench) syncBreakpoints() {
	d := &w.debug
	d.changed = false
	lines := w.breakpointLines()
	if !slices.Equal(d.lines, lines) {
		d.lines = lines
		session, source := d.session, dap.SourceBreakpoints{Path: w.doc.Path(), Lines: lines}
		startWindowJob(&d.update, w.files.wake, func(ctx context.Context) error {
			return session.SetBreakpoints(ctx, source)
		})
		return
	}
	for _, bp := range d.state.Breakpoints {
		state := editor.BreakpointRejected
		if bp.Verified && sameFilePath(filepath.Clean(bp.Path), w.doc.Path()) {
			state = editor.BreakpointVerified
		}
		w.doc.SetBreakpointBinding(bp.RequestedLine, bp.Line, state)
	}
}
