package dap

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"motty/internal/studio/stdioframe"
	"motty/internal/studio/toolprocess"
)

const (
	maxRequests    = 32
	MaxBreakpoints = 1024
)

type Config struct {
	AdapterID    string
	Mode         Mode
	Arguments    json.RawMessage // adapter-specific launch/attach object
	Breakpoints  []SourceBreakpoints
	StartTimeout time.Duration
	StopTimeout  time.Duration
	// A dedicated local adapter that builds synchronously may not read a
	// disconnect until after the build. Its transport must own the whole tree.
	AbortPendingLaunch bool
	Wake               func() // optional nonblocking, thread-safe UI invalidator
}

// Adapter is an explicitly selected local executable. Studio does not search
// PATH, install adapters, or dispatch server-initiated commands.
type Adapter = toolprocess.Config

// Session owns one adapter connection. No methods touch the editor or wait on
// UI callbacks. Call Control, Inspect and Close from a worker if used by a UI.
type Session struct {
	mu          sync.RWMutex
	state       Snapshot
	wake        func()
	commands    chan job
	canceled    chan struct{}
	stop        chan struct{}
	stopOnce    sync.Once
	retryDetach chan struct{}
	done        chan struct{}
}

type job struct {
	ctx     context.Context
	command string
	args    json.RawMessage
	control bool
	write   bool
	source  *SourceBreakpoints
	stopID  uint64
	reply   chan result
}

type result struct {
	body json.RawMessage
	err  error
}

type pendingRequest struct {
	command      string
	job          *job
	epoch        uint64
	cancelSent   bool
	capabilities Capabilities
}

type machine struct {
	s       *Session
	config  Config
	state   Snapshot
	out     chan []byte
	pending map[int]pendingRequest
	seq     int
	control int
	writing int

	initialized   bool // initialize response
	readyEvent    bool // initialized event
	acceptedStart bool // launch/attach response
	configured    bool // breakpoint/configuration notifications complete
	configIndex   int
	stopID, epoch uint64
	exited        bool
	disconnecting bool
	failure       error
	finished      bool
	endingAt      time.Time
}

func prepare(config Config) (Config, error) {
	if config.Mode != Launch && config.Mode != Attach {
		return config, errors.New("DAP session requires launch or attach mode")
	}
	if strings.TrimSpace(config.AdapterID) == "" {
		return config, errors.New("DAP session requires an adapter ID")
	}
	args := bytes.TrimSpace(config.Arguments)
	if len(args) > 1<<20 || len(args) > 0 && (args[0] != '{' || !json.Valid(args)) {
		return config, errors.New("DAP launch/attach arguments must be a JSON object")
	}
	config.Arguments = slices.Clone(args)
	if len(config.Arguments) == 0 {
		config.Arguments = json.RawMessage(`{}`)
	}
	if config.StartTimeout <= 0 {
		config.StartTimeout = 15 * time.Second
	}
	if config.StopTimeout <= 0 {
		config.StopTimeout = time.Second
	}
	if len(config.Breakpoints) > MaxBreakpoints {
		return config, errors.New("too many DAP breakpoint sources")
	}
	config.Breakpoints = slices.Clone(config.Breakpoints)
	paths := make(map[string]bool, len(config.Breakpoints))
	count := 0
	for i, bp := range config.Breakpoints {
		if bp.Path == "" || paths[bp.Path] || len(bp.Points) > MaxBreakpoints-count {
			return config, errors.New("invalid or duplicate DAP breakpoint source")
		}
		paths[bp.Path] = true
		points, err := normalizePoints(bp.Points)
		if err != nil {
			return config, err
		}
		config.Breakpoints[i].Points = points
		count += len(points)
	}
	return config, nil
}

// Start takes ownership of a full-duplex connection on success. Close must
// unblock concurrent reads/writes. The handshake runs in the background.
func Start(ctx context.Context, stream io.ReadWriteCloser, config Config) (*Session, error) {
	config, err := prepare(config)
	if err != nil {
		return nil, err
	}
	if stream == nil {
		return nil, errors.New("DAP session requires a transport")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return start(ctx, stream, config), nil
}

// StartAdapter opens the local process and passes its stdio to the session.
// Start it from a worker, not on the window thread.
func StartAdapter(ctx context.Context, adapter Adapter, config Config) (*Session, error) {
	config, err := prepare(config)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	process, err := toolprocess.Start(adapter)
	if err != nil {
		return nil, fmt.Errorf("start DAP adapter: %w", err)
	}
	return start(ctx, process, config), nil
}

func start(ctx context.Context, stream io.ReadWriteCloser, config Config) *Session {
	state := Snapshot{Phase: Initializing}
	for _, source := range config.Breakpoints {
		for _, point := range source.Points {
			state.Breakpoints = append(state.Breakpoints, Breakpoint{Path: source.Path, RequestedPath: source.Path, RequestedLine: point.Line, Line: point.Line})
		}
	}
	s := &Session{state: cloneState(state), wake: config.Wake, commands: make(chan job, maxRequests),
		canceled: make(chan struct{}, 1), stop: make(chan struct{}), retryDetach: make(chan struct{}, 1), done: make(chan struct{})}
	m := &machine{s: s, config: config, state: state, out: make(chan []byte, maxRequests), pending: make(map[int]pendingRequest)}
	go m.run(ctx, stream)
	return s
}

func cloneState(state Snapshot) Snapshot {
	state.Breakpoints = slices.Clone(state.Breakpoints)
	state.Output = slices.Clone(state.Output)
	if state.Stop != nil {
		stop := *state.Stop
		stop.HitBreakpointIDs = slices.Clone(stop.HitBreakpointIDs)
		state.Stop = &stop
	}
	return state
}

func (s *Session) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneState(s.state)
}

func (s *Session) IsPaused(stopID uint64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.Configured && s.state.Stop != nil && s.state.Stop.ID == stopID
}

func (s *Session) Done() <-chan struct{} { return s.done }

// Close requests disconnect and waits for transport/process cleanup. For an
// attached target the session does not request termination. A caller's wait
// may expire. Attach keeps the adapter alive for retry after a timeout.
func (s *Session) Close(ctx context.Context) error {
	s.stopOnce.Do(func() { close(s.stop) })
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RetryDetach is only actionable after an unconfirmed attach disconnect.
func (s *Session) RetryDetach() {
	if !s.Snapshot().DetachUnknown {
		return
	}
	select {
	case s.retryDetach <- struct{}{}:
	default:
	}
}

func (s *Session) Control(ctx context.Context, command Command, threadID int) error {
	var stopID uint64
	if command != Pause {
		s.mu.RLock()
		if s.state.Stop != nil {
			stopID = s.state.Stop.ID
		}
		s.mu.RUnlock()
	}
	return s.ControlAt(ctx, command, threadID, stopID)
}

// ControlAt preserves the pause observed by a UI before it dispatched work.
// A worker must not accidentally step a newer stop on the same thread.
func (s *Session) ControlAt(ctx context.Context, command Command, threadID int, stopID uint64) error {
	switch command {
	case Pause, Continue, Next, StepIn, StepOut:
	default:
		return ErrState
	}
	if threadID < 0 {
		return ErrState
	}
	_, err := s.request(ctx, job{command: string(command), control: true, stopID: stopID}, struct {
		ThreadID int `json:"threadId"`
	}{threadID})
	return err
}

func normalizePoints(points []SourceBreakpoint) ([]SourceBreakpoint, error) {
	if len(points) > MaxBreakpoints {
		return nil, errors.New("too many DAP breakpoints")
	}
	points = slices.Clone(points)
	slices.SortFunc(points, func(a, b SourceBreakpoint) int { return cmp.Compare(a.Line, b.Line) })
	points = slices.Compact(points)
	for i, p := range points {
		if p.Line < 1 || i > 0 && p.Line == points[i-1].Line {
			return nil, errors.New("invalid or conflicting DAP breakpoint line")
		}
	}
	return points, nil
}

// SetBreakpoints replaces or adds a source's entire set, including an
// empty set. A replacement survives changes of the current stopped thread.
func (s *Session) SetBreakpoints(ctx context.Context, source SourceBreakpoints) error {
	if source.Path == "" {
		return ErrState
	}
	points, err := normalizePoints(source.Points)
	if err != nil {
		return err
	}
	source.Points = points
	_, err = s.request(ctx, job{command: "setBreakpoints", source: &source}, nil)
	return err
}

func (j *job) inspection() bool { return !j.control && !j.write && j.source == nil }

// Inspect reads data for the named stop. Recheck IsPaused before publishing
// returned data back to the UI, including results from typed inspections.
func (s *Session) Inspect(ctx context.Context, stopID uint64, command string, args any) (json.RawMessage, error) {
	switch command {
	case "threads", "stackTrace", "scopes", "variables":
		return s.request(ctx, job{command: command, stopID: stopID}, args)
	default:
		return nil, ErrState
	}
}

func (s *Session) request(ctx context.Context, j job, args any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-s.done:
		return nil, ErrClosed
	case <-s.stop:
		return nil, ErrClosed
	default:
	}
	var raw json.RawMessage
	if args != nil {
		var err error
		raw, err = json.Marshal(args)
		if err != nil {
			return nil, err
		}
		if len(raw) > 1<<20 {
			return nil, errors.New("DAP arguments exceed the request limit")
		}
	}
	j.ctx, j.args, j.reply = ctx, raw, make(chan result, 1)
	select {
	case s.commands <- j:
	default:
		return nil, ErrBusy
	}
	select {
	case r := <-j.reply:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if j.inspection() && r.err == nil && !s.IsPaused(j.stopID) {
			return nil, ErrStaleStop
		}
		return r.body, r.err
	case <-ctx.Done():
		select {
		case s.canceled <- struct{}{}:
		default:
		}
		return nil, ctx.Err()
	case <-s.done:
		return nil, ErrClosed
	}
}

func (m *machine) publish() {
	m.s.mu.Lock()
	m.s.state = cloneState(m.state)
	m.s.mu.Unlock()
	if m.s.wake != nil {
		m.s.wake()
	}
}

func (m *machine) send(message wireMessage) error {
	m.seq++
	message.Seq = m.seq
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if len(body) > stdioframe.MaxBody {
		return errors.New("DAP message is too large")
	}
	select {
	case m.out <- body:
		return nil
	default:
		return ErrBusy
	}
}

func (m *machine) ask(command string, args any, j *job) error {
	if len(m.pending) >= maxRequests {
		return ErrBusy
	}
	var raw json.RawMessage
	if args != nil {
		var err error
		raw, err = json.Marshal(args)
		if err != nil {
			return err
		}
	}
	if err := m.send(wireMessage{Type: "request", Command: command, Arguments: raw}); err != nil {
		return err
	}
	m.pending[m.seq] = pendingRequest{command: command, job: j, epoch: m.epoch, capabilities: m.state.Capabilities}
	if j != nil && j.write {
		m.writing = m.seq
	}
	if j != nil && j.control {
		m.control = m.seq
	}
	return nil
}

func (m *machine) run(ctx context.Context, stream io.ReadWriteCloser) {
	incoming, writeFailure, halt := make(chan packet, 8), make(chan error, 1), make(chan struct{})
	var workers sync.WaitGroup
	workers.Go(func() { m.s.read(stream, incoming, halt) })
	workers.Go(func() { m.s.write(stream, m.out, writeFailure, halt) })
	defer func() {
		close(halt)
		if err := stream.Close(); err != nil && m.failure == nil {
			m.failure = fmt.Errorf("close DAP transport: %w", err)
		}
		workers.Wait()
		m.state.DetachUnknown = false
		m.state.Phase = Ended
		if m.failure != nil {
			m.state.Phase, m.state.Failure = Failed, m.failure.Error()
		}
		m.state.Stop = nil
		m.publish()
		close(m.s.done)
	}()
	initial := map[string]any{
		"clientID": "motty-studio", "clientName": "Motty Studio", "adapterID": m.config.AdapterID,
		"linesStartAt1": true, "columnsStartAt1": true, "pathFormat": "path",
		"supportsVariableType": true, "supportsVariablePaging": true,
	}
	if err := m.ask("initialize", initial, nil); err != nil {
		m.failure = err
		return
	}
	startup := time.NewTimer(m.config.StartTimeout)
	defer startup.Stop()
	startupDeadline := startup.C
	var ending *time.Timer
	var timerAt time.Time
	var endDeadline <-chan time.Time
	defer func() {
		if ending != nil {
			ending.Stop()
		}
	}()
	closeRequest, parentDone := m.s.stop, ctx.Done()
	for !m.finished {
		select {
		case p := <-incoming:
			if p.err != nil {
				m.transportFailed(p.err)
			} else if err := m.receive(p.message); err != nil {
				m.end(err, true)
			}
		case err := <-writeFailure:
			m.transportFailed(err)
		case j := <-m.s.commands:
			m.userRequest(j)
		case <-m.s.canceled:
			m.removeJobs(func(j *job) bool { return j.ctx.Err() != nil }, context.Canceled)
		case <-closeRequest:
			closeRequest = nil
			m.end(nil, true)
		case <-parentDone:
			parentDone = nil
			m.end(nil, true)
		case <-startupDeadline:
			startupDeadline = nil
			m.end(errors.New("DAP startup timed out"), true)
		case <-m.s.retryDetach:
			if m.state.DetachUnknown {
				m.state.DetachUnknown = false
				clear(m.pending) // only the newest disconnect attempt owns the timeout
				m.endingAt = time.Now().Add(m.config.StopTimeout)
				m.publish()
				if err := m.disconnect(false); err != nil {
					m.markDetachUnknown()
				}
			}
		case <-endDeadline:
			if !m.disconnecting {
				m.end(nil, false) // adapter sent exited but omitted terminated
			} else if m.config.Mode == Attach && !m.exited {
				m.markDetachUnknown()
			} else {
				if m.failure == nil {
					m.failure = errors.New("DAP disconnect timed out; adapter closed")
				}
				m.finished = true // close stream and reap a nonresponsive local adapter
			}
		}
		if startupDeadline != nil && (m.state.Configured || !m.endingAt.IsZero()) {
			startup.Stop()
			startupDeadline = nil
		}
		if !m.endingAt.IsZero() && !m.endingAt.Equal(timerAt) {
			timerAt = m.endingAt
			if ending == nil {
				ending = time.NewTimer(time.Until(timerAt))
				endDeadline = ending.C
			} else {
				ending.Reset(time.Until(timerAt))
			}
		}
	}
}

func (m *machine) transportFailed(err error) {
	if m.disconnecting && m.config.Mode == Attach && !m.exited {
		m.failure = errors.New("connection lost; detach outcome unknown")
	}
	if m.failure == nil && !m.disconnecting && !m.exited {
		m.failure = fmt.Errorf("DAP connection lost: %w", err)
	}
	m.finished = true
}

func (m *machine) end(err error, terminate bool) {
	if m.disconnecting {
		return
	}
	m.failure, m.disconnecting = err, true
	m.state.Phase, m.state.Stop = Ending, nil
	m.endingAt = time.Now().Add(m.config.StopTimeout)
	m.removeJobs(func(*job) bool { return true }, ErrClosed)
	m.publish()
	if !m.initialized || (terminate && m.config.AbortPendingLaunch && m.config.Mode == Launch && !m.readyEvent && !m.acceptedStart) {
		m.finished = true
		return
	}
	clear(m.pending) // abandoned startup responses cannot change phase
	if err := m.disconnect(terminate); err != nil {
		if m.config.Mode == Attach {
			m.markDetachUnknown()
			return
		}
		m.finished = true
	}
}

func (m *machine) markDetachUnknown() {
	m.endingAt = time.Time{}
	m.state.DetachUnknown = true
	m.publish()
}

func (m *machine) disconnect(terminate bool) error {
	// Older adapters use the DAP defaults: launch terminates, attach detaches.
	// With the capability, be explicit and never ask to kill an attached process.
	var args any
	if m.state.Capabilities.TerminateDebuggee {
		args = map[string]bool{"terminateDebuggee": terminate && m.config.Mode == Launch && !m.exited}
	}
	return m.ask("disconnect", args, nil)
}
