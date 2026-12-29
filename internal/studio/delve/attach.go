package delve

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"motty/internal/studio/dap"
	"motty/internal/studio/document"
)

// Process contains only the identity shown for confirmation, never arguments
// or environment. PID alone is not an identity.
type Process struct {
	PID     uint32
	Path    string
	Started time.Time
}

// No preference or environment override. Revisit only after the crash probe
// passes with a debugger that protects the target on abnormal exit.
func AttachBlocker() string {
	return "Attach disabled: Windows may end the target if Delve exits unexpectedly."
}

func (c Config) Attach(ctx context.Context, target Process, file document.Version, sources []Source, wake func()) (*dap.Session, error) {
	if reason := AttachBlocker(); reason != "" {
		return nil, errors.New(reason)
	}
	if !c.CanDebug(file.Path()) {
		return nil, errors.New("select a saved source in the debug scope")
	}
	sets, err := c.checkedSources(ctx, file, sources)
	if err != nil {
		return nil, err
	}
	stream, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	session, err := c.attachLocal(ctx, stream, target, sets, wake)
	if err != nil {
		stream.Close()
	}
	return session, err
}

func (c Config) attachLocal(ctx context.Context, stream *transport, target Process, sets []dap.SourceBreakpoints, wake func()) (*dap.Session, error) {
	current, err := c.process(target.PID)
	if err != nil || current != target {
		return nil, errors.New("target exited, changed or is inaccessible")
	}
	args, err := json.Marshal(map[string]any{"mode": "local", "processId": target.PID, "stopOnEntry": true})
	if err != nil {
		return nil, err
	}
	stream.attached = true
	return dap.Start(ctx, stream, dap.Config{AdapterID: "go", Mode: dap.Attach, Arguments: args, Breakpoints: sets, Wake: wake, StopTimeout: 5 * time.Second})
}
