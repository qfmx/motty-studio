package workbench

import (
	"context"
	"errors"
	"slices"
	"time"

	"motty/internal/studio/dap"
	"motty/internal/studio/delve"
	"motty/internal/studio/document"
)

type debugStart struct {
	session *dap.Session
	err     error
}

type debugState struct {
	target      delve.Process
	afterDetach func()
	picker      processPicker
	config      *delve.Config
	cancel      context.CancelFunc
	starting    <-chan debugStart
	session     *dap.Session
	stopping    bool
	state       dap.Snapshot
	message     string

	sent         map[string]breakpointFile
	bindings     map[int]dap.Breakpoint
	skipped      delve.InvalidSources
	opened       map[string]document.Stamp
	launched     time.Time
	changed      bool
	update       windowJob[error]
	control      windowJob[error]
	inspection   *debugInspection
	write        windowJob[error]
	writeUnknown bool
	view         string
}

// ConfigureDelve installs the explicit launch target before opening the window.
func (w *Workbench) ConfigureDelve(config delve.Config) {
	w.debug.config = &config
	w.loadDebugBreakpoints()
	w.observeSource()
}

func (w *Workbench) canDebug() bool {
	d := &w.debug
	if d.config == nil || d.cancel != nil || w.files.busy || w.files.batch != nil || w.files.conflict || w.files.comparing || !d.config.CanDebug(w.doc.Path()) {
		return false
	}
	// Never send line numbers from a background draft to a disk build.
	for _, e := range w.entries {
		if d.config.CanDebug(e.doc.Path()) && (e.doc.Dirty() || e.writes.done != nil) {
			return false
		}
	}
	return true
}

func (w *Workbench) startDebug() { w.launchDebug(nil) }

func (w *Workbench) launchDebug(skipped delve.InvalidSources) {
	w.startSession(skipped, delve.Process{})
}

func (w *Workbench) startSession(skipped delve.InvalidSources, target delve.Process) {
	if !w.canDebug() || target.PID != 0 && delve.AttachBlocker() != "" {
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
	config, wake := w.debug.config, w.files.wake
	w.bpView.visible = false
	w.debug.picker.job.stop()
	w.debug = debugState{target: target,
		config: config, cancel: cancel, starting: ready, skipped: skipped,
		sent: make(map[string]breakpointFile), launched: time.Now(),
		opened: map[string]document.Stamp{sourceKey(w.doc.Path()): draft.Base.Stamp()},
	}
	sources := w.launchSources(&w.debug)
	w.projectBreakpoints()
	go func() {
		var session *dap.Session
		var err error
		if target.PID != 0 {
			session, err = config.Attach(ctx, target, draft.Base, sources, wake)
		} else {
			session, err = config.Start(ctx, draft.Base, sources, wake)
		}
		ready <- debugStart{session, err}
		wake()
	}()
}

func (w *Workbench) debugSourceChanged() {
	if w.debug.cancel == nil || w.debug.stopping {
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
	d.write.stop()
	w.clearInspection()
	d.bindings, d.sent, d.opened, d.skipped = nil, nil, nil, nil
	w.projectBreakpoints()
}

// CloseDebugger runs after the window loop. A launch still connecting must be
// canceled and joined even when its first wake never reached the window.
func (w *Workbench) CloseDebugger() {
	w.debug.picker.job.stop()
	w.stopDebug()
	w.debug.join()
}

func (d *debugState) join() {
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

func (d *debugState) canControl(command dap.Command) bool {
	if d.writeLocked() || d.session == nil || d.stopping || !d.state.Configured || d.control.done != nil || d.changed || d.update.done != nil {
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
	if reply, ok := d.picker.job.poll(); ok {
		d.picker.result = reply
	}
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
					if invalid, ok := result.err.(delve.InvalidSources); ok && d.target.PID == 0 {
						w.bpView.invalid = invalid
						w.bpView.review = true
					}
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
	if d.write.done != nil && (d.state.Phase == dap.Failed || d.state.Phase == dap.Ending || d.state.Phase == dap.Ended) {
		d.writeUnknown = true
	}
	switch d.state.Phase {
	case dap.Ended, dap.Failed:
		w.stopDebug()
		d.session, d.cancel, d.stopping = nil, nil, false
		after := d.afterDetach
		d.target, d.afterDetach = delve.Process{}, nil
		if after != nil && d.state.Phase == dap.Ended {
			after()
		}
		return
	case dap.Ending:
		w.stopDebug()
		return
	}
	if d.stopping || !d.state.Configured {
		return
	}
	if d.update.done == nil && (updated || d.changed || previous.Capabilities != d.state.Capabilities || !previous.Configured || !slices.Equal(previous.Breakpoints, d.state.Breakpoints)) {
		w.syncBreakpoints()
	}
	w.syncInspection()
	w.pollWrite()
}
