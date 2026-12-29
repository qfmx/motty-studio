package dap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"
)

func (m *machine) receive(msg wireMessage) error {
	switch msg.Type {
	case "event":
		return m.event(msg)
	case "response":
		return m.response(msg)
	case "request":
		// No reverse-request capabilities are advertised. Never launch a
		// terminal, start another session or run an adapter-supplied command.
		success := false
		return m.send(wireMessage{Type: "response", Command: msg.Command, RequestSeq: msg.Seq,
			Success: &success, Message: "Reverse request is not supported"})
	}
	return nil
}

func (m *machine) response(msg wireMessage) error {
	p, ok := m.pending[msg.RequestSeq]
	if !ok {
		return nil // late result from a canceled/invalidated request
	}
	delete(m.pending, msg.RequestSeq)
	if p.command != msg.Command {
		return errors.New("DAP response command does not match request")
	}
	if msg.RequestSeq == m.writing {
		m.writing = 0
	}
	if msg.RequestSeq == m.control {
		m.control = 0
	}
	var rejected error
	if !*msg.Success {
		message := bounded(msg.Message, 512)
		var detail struct{ Error struct{ Format string } }
		if json.Unmarshal(msg.Body, &detail) == nil && detail.Error.Format != "" {
			message = bounded(detail.Error.Format, 512)
		}
		if message == "" {
			message = "adapter rejected the request"
		}
		rejected = fmt.Errorf("DAP %s: %s", p.command, message)
	}
	if p.job != nil {
		if rejected == nil && p.job.source != nil {
			if err := m.bindBreakpoints(*p.job.source, p.capabilities, msg.Body); err != nil {
				p.job.reply <- result{err: err}
				return err
			}
		}
		if rejected == nil && p.job.control && p.command != string(Pause) && p.epoch == m.epoch {
			// Some adapters don't emit continued for an explicit continue/step.
			// An intervening stop event wins over this older acknowledgement.
			m.running()
		}
		p.job.reply <- result{msg.Body, rejected}
		return nil
	}
	if p.command == "disconnect" {
		if rejected != nil && m.config.Mode == Attach && !m.exited {
			m.markDetachUnknown()
			return nil
		}
		if m.failure == nil {
			m.failure = rejected
		}
		m.finished = true
		return nil
	}
	if m.exited {
		return nil
	}
	if rejected != nil {
		return rejected
	}
	switch p.command {
	case "initialize":
		if len(msg.Body) > 0 && json.Unmarshal(msg.Body, &m.state.Capabilities) != nil {
			return errors.New("invalid DAP initialize capabilities")
		}
		m.initialized = true
		m.state.Phase = Configuring
		m.publish()
		if err := m.ask(string(m.config.Mode), m.config.Arguments, nil); err != nil {
			return err
		}
		if m.readyEvent {
			return m.configureNext()
		}
	case string(Launch), string(Attach):
		m.acceptedStart = true
		m.finishStartup()
	case "setBreakpoints":
		if err := m.bindBreakpoints(m.config.Breakpoints[m.configIndex], p.capabilities, msg.Body); err != nil {
			return err
		}
		m.configIndex++
		return m.configureNext()
	case "configurationDone":
		m.configured = true
		m.finishStartup()
	}
	return nil
}

func breakpointArgs(source SourceBreakpoints) any {
	points := source.Points
	if points == nil {
		points = []SourceBreakpoint{}
	}
	return struct {
		Source      wireSource         `json:"source"`
		Breakpoints []SourceBreakpoint `json:"breakpoints"`
	}{wireSource{source.Path}, points}
}

// Filter whole points, never individual fields. Even an empty replacement
// must be sent to clear a previously installed point on this source.
func (m *machine) supportedArgs(source SourceBreakpoints) any {
	source.Points = slices.DeleteFunc(slices.Clone(source.Points), func(p SourceBreakpoint) bool { return p.Unsupported(m.state.Capabilities) != "" })
	return breakpointArgs(source)
}

func (m *machine) bindBreakpoints(source SourceBreakpoints, sent Capabilities, raw json.RawMessage) error {
	var body struct {
		Breakpoints []wireBreakpoint `json:"breakpoints"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Breakpoints == nil {
		return errors.New("invalid DAP setBreakpoints result")
	}
	// Adapter-created entries can appear before a replacement response. Only
	// replace this requested source, including any now-claimed adapter IDs.
	bound := make([]Breakpoint, len(source.Points))
	ids := make(map[int]bool)
	for i, point := range source.Points {
		if reason := point.Unsupported(sent); reason != "" {
			bound[i] = Breakpoint{RequestedPath: source.Path, Path: source.Path, Line: point.Line, RequestedLine: point.Line, Unsupported: true, Message: reason}
			continue
		}
		if len(body.Breakpoints) == 0 {
			return errors.New("missing DAP breakpoint result")
		}
		bp := body.Breakpoints[0]
		body.Breakpoints = body.Breakpoints[1:]
		bound[i] = bp.breakpoint(source.Path, point.Line)
		if bp.ID != nil {
			ids[*bp.ID] = true
		}
	}
	if len(body.Breakpoints) != 0 {
		return errors.New("unexpected DAP breakpoint result")
	}
	kept := make([]Breakpoint, 0, len(m.state.Breakpoints)+len(bound))
	at := -1
	for _, bp := range m.state.Breakpoints {
		if bp.RequestedPath == source.Path {
			if at < 0 {
				at = len(kept)
			}
			continue
		}
		if bp.RequestedLine == 0 && bp.HasID && ids[bp.ID] {
			continue
		}
		kept = append(kept, bp)
	}
	if at < 0 {
		at = len(kept)
	}
	if len(kept)+len(bound) > MaxBreakpoints {
		return ErrState
	}
	m.state.Breakpoints = slices.Insert(kept, at, bound...)
	m.publish()
	return nil
}

func (m *machine) configureNext() error {
	if m.configIndex < len(m.config.Breakpoints) {
		return m.ask("setBreakpoints", m.supportedArgs(m.config.Breakpoints[m.configIndex]), nil)
	}
	if m.state.Capabilities.ConfigurationDone {
		return m.ask("configurationDone", nil, nil)
	}
	m.configured = true
	m.finishStartup()
	return nil
}

func (m *machine) finishStartup() {
	if m.configured && m.acceptedStart {
		m.state.Configured = true
		if m.state.Phase == Configuring {
			m.state.Phase = Running
		}
		m.publish()
	}
}

func (m *machine) event(msg wireMessage) error {
	if (m.disconnecting || m.exited) && msg.Event != "output" && msg.Event != "terminated" && msg.Event != "exited" {
		return nil
	}
	switch msg.Event {
	case "capabilities":
		// Events are partial updates, including explicit false values.
		update := struct{ Capabilities Capabilities }{m.state.Capabilities}
		if json.Unmarshal(msg.Body, &update) != nil {
			return errors.New("invalid DAP capabilities event")
		}
		m.state.Capabilities = update.Capabilities
		m.publish()
	case "initialized":
		if m.readyEvent {
			return nil
		}
		m.readyEvent = true
		if m.initialized {
			return m.configureNext()
		}
	case "stopped":
		var body struct {
			Reason            string `json:"reason"`
			Description       string `json:"description"`
			ThreadID          *int   `json:"threadId"`
			AllThreadsStopped bool   `json:"allThreadsStopped"`
			HitBreakpointIDs  []int  `json:"hitBreakpointIds"`
		}
		if json.Unmarshal(msg.Body, &body) != nil || body.Reason == "" || (body.ThreadID != nil && *body.ThreadID < 0) {
			return errors.New("invalid DAP stopped event")
		}
		if !m.initialized {
			return errors.New("DAP stopped before initialization")
		}
		m.epoch++
		m.stopID++
		stop := &Stop{ID: m.stopID, Reason: bounded(body.Reason, 128), Description: bounded(body.Description, 512),
			AllThreadsStopped: body.AllThreadsStopped, HitBreakpointIDs: slices.Clone(body.HitBreakpointIDs[:min(MaxBreakpoints, len(body.HitBreakpointIDs))])}
		if body.ThreadID != nil {
			stop.ThreadID, stop.HasThread = *body.ThreadID, true
		}
		m.state.Phase, m.state.Stop = Paused, stop
		m.publish()
		m.removeJobs((*job).inspection, ErrStaleStop)
	case "continued":
		if m.initialized {
			m.running()
		}
	case "output":
		var body struct {
			Category, Output string
			Source           wireSource
			Line             int
		}
		if json.Unmarshal(msg.Body, &body) != nil {
			return errors.New("invalid DAP output event")
		}
		m.output(body.Category, body.Output, body.Source.Path, body.Line)
	case "breakpoint":
		return m.breakpointEvent(msg.Body)
	case "exited":
		var body struct {
			ExitCode *int `json:"exitCode"`
		}
		if json.Unmarshal(msg.Body, &body) != nil || body.ExitCode == nil {
			return errors.New("invalid DAP exited event")
		}
		m.exited = true
		m.state.HasExitCode, m.state.ExitCode = true, *body.ExitCode
		m.state.Phase, m.state.Stop = Ending, nil
		if m.endingAt.IsZero() {
			m.endingAt = time.Now().Add(m.config.StopTimeout)
		}
		m.publish()
		m.removeJobs(func(*job) bool { return true }, ErrClosed)
	case "terminated":
		m.end(nil, false)
	}
	return nil
}

func (m *machine) output(category, output, path string, line int) {
	if output == "" {
		return
	}
	const limit = 128
	if len(m.state.Output) == limit {
		copy(m.state.Output, m.state.Output[1:])
		m.state.Output = m.state.Output[:limit-1]
	}
	m.state.Output = append(m.state.Output, Output{Category: bounded(category, 64), Text: bounded(output, 4096), Path: bounded(path, 1024), Line: max(0, line)})
	m.publish()
}

func bounded(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func (m *machine) breakpointEvent(raw json.RawMessage) error {
	var event struct {
		Reason     string         `json:"reason"`
		Breakpoint wireBreakpoint `json:"breakpoint"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return errors.New("invalid DAP breakpoint event")
	}
	if event.Breakpoint.ID == nil {
		return nil // without an ID the event cannot be matched reliably
	}
	for i, old := range m.state.Breakpoints {
		if !old.HasID || old.ID != *event.Breakpoint.ID {
			continue
		}
		switch event.Reason {
		case "changed", "new":
			bp := event.Breakpoint.breakpoint(old.Path, old.RequestedLine)
			bp.RequestedPath = old.RequestedPath
			if event.Breakpoint.Line <= 0 {
				bp.Line = old.Line
			}
			m.state.Breakpoints[i] = bp
		case "removed":
			if old.RequestedLine == 0 {
				m.state.Breakpoints = slices.Delete(m.state.Breakpoints, i, i+1)
			} else {
				old.Verified, old.HasID, old.ID = false, false, 0
				old.Message = "Removed by debug adapter"
				m.state.Breakpoints[i] = old
			}
		}
		m.publish()
		return nil
	}
	if event.Reason == "new" && len(m.state.Breakpoints) < MaxBreakpoints {
		m.state.Breakpoints = append(m.state.Breakpoints, event.Breakpoint.breakpoint("", 0))
		m.publish()
	}
	return nil
}

func (m *machine) running() {
	m.epoch++
	m.state.Phase, m.state.Stop = Running, nil
	m.publish()
	m.removeJobs((*job).inspection, ErrStaleStop)
}

func (m *machine) userRequest(j job) {
	if err := j.ctx.Err(); err != nil {
		j.reply <- result{err: err}
		return
	}
	if m.disconnecting || m.exited {
		j.reply <- result{err: ErrClosed}
		return
	}
	if !m.state.Configured {
		j.reply <- result{err: ErrState}
		return
	}
	if m.writing != 0 && (j.control || j.write) || j.write && m.control != 0 {
		j.reply <- result{err: ErrBusy}
		return
	}
	if j.write && !m.state.Capabilities.SetVariable {
		j.reply <- result{err: ErrState}
		return
	}
	if j.source != nil {
		for _, p := range m.pending {
			if p.command == "setBreakpoints" {
				j.reply <- result{err: ErrBusy}
				return
			}
		}
		count := len(j.source.Points)
		for _, bp := range m.state.Breakpoints {
			if bp.RequestedPath != j.source.Path {
				count++
			}
		}
		if count > MaxBreakpoints {
			j.reply <- result{err: ErrState}
			return
		}
	} else if j.control {
		if m.control != 0 {
			j.reply <- result{err: ErrBusy}
			return
		}
		want := Paused
		if j.command == string(Pause) {
			want = Running
		}
		if m.state.Phase != want {
			j.reply <- result{err: ErrState}
			return
		}
		if want == Paused && (m.state.Stop == nil || m.state.Stop.ID != j.stopID) {
			j.reply <- result{err: ErrStaleStop}
			return
		}
	} else if m.state.Stop == nil || m.state.Stop.ID != j.stopID {
		j.reply <- result{err: ErrStaleStop}
		return
	}
	var args any
	if j.source != nil {
		args = m.supportedArgs(*j.source)
	} else if len(j.args) != 0 {
		args = j.args
	}
	if err := m.ask(j.command, args, &j); err != nil {
		j.reply <- result{err: err}
	}
}

func (m *machine) removeJobs(match func(*job) bool, why error) {
	for id, p := range m.pending {
		if p.job == nil || !match(p.job) {
			continue
		}
		if why == context.Canceled && !p.job.inspection() {
			// An adapter can still apply a canceled control or breakpoint set.
			// Retain correlation until its reply or teardown.
			if !p.cancelSent && !p.job.write {
				p.cancelSent = true
				m.pending[id] = p
				m.cancelAdapterRequest(id)
			}
			continue
		}
		delete(m.pending, id)
		if id == m.control {
			m.control = 0
		}
		err := why
		if ctxErr := p.job.ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		p.job.reply <- result{err: err}
		m.cancelAdapterRequest(id)
	}
}

func (m *machine) cancelAdapterRequest(id int) {
	if m.state.Capabilities.CancelRequest && !m.disconnecting {
		args := json.RawMessage(fmt.Appendf(nil, `{"requestId":%d}`, id))
		_ = m.send(wireMessage{Type: "request", Command: "cancel", Arguments: args})
	}
}
