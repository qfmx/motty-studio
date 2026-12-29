// Package dap implements a local Debug Adapter Protocol session. It does not
// choose a debugger, launch a project by itself, or depend on the Studio UI.
package dap

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"motty/internal/studio/stdioframe"
)

type Mode string

const (
	Launch Mode = "launch"
	Attach Mode = "attach"
)

type Phase string

const (
	Initializing Phase = "initializing"
	Configuring  Phase = "configuring"
	Running      Phase = "running"
	Paused       Phase = "paused"
	Ending       Phase = "ending"
	Ended        Phase = "ended"
	Failed       Phase = "failed"
)

type Capabilities struct {
	ConditionalBreakpoints bool `json:"supportsConditionalBreakpoints"`
	LogPoints              bool `json:"supportsLogPoints"`
	SetVariable            bool `json:"supportsSetVariable"`
	ConfigurationDone      bool `json:"supportsConfigurationDoneRequest"`
	TerminateDebuggee      bool `json:"supportTerminateDebuggee"`
	CancelRequest          bool `json:"supportsCancelRequest"`
	DelayedStackTrace      bool `json:"supportsDelayedStackTraceLoading"`
}

type SourceBreakpoint struct {
	Line       int    `json:"line"`
	Condition  string `json:"condition,omitempty"`
	LogMessage string `json:"logMessage,omitempty"`
}

type SourceBreakpoints struct {
	Path   string
	Points []SourceBreakpoint
}

func (p SourceBreakpoint) Unsupported(c Capabilities) string {
	switch {
	case p.Condition != "" && !c.ConditionalBreakpoints:
		return "Adapter does not support conditional breakpoints"
	case p.LogMessage != "" && !c.LogPoints:
		return "Adapter does not support logpoints"
	}
	return ""
}

type Breakpoint struct {
	Unsupported   bool
	Path          string
	RequestedPath string // original source, even when the adapter substitutes a path
	RequestedLine int    // zero for adapter-created breakpoints
	Line          int    // actual line when reported, otherwise the requested line
	Verified      bool
	Message       string
	ID            int
	HasID         bool
}

type Stop struct {
	ID                uint64 // changes on every stopped event
	ThreadID          int
	HasThread         bool
	AllThreadsStopped bool
	Reason            string
	Description       string
	HitBreakpointIDs  []int
}

type Output struct {
	Path     string
	Line     int
	Category string
	Text     string
}

// Snapshot is a detached copy of the state; Stop and output are not wire buffers.
// Phase Paused may arrive before the startup handshake is complete. Controls
// and inspections become available when Configured is true.
type Snapshot struct {
	DetachUnknown bool
	Phase         Phase
	Configured    bool
	Capabilities  Capabilities
	Stop          *Stop
	Breakpoints   []Breakpoint
	Output        []Output // bounded tail, oldest first
	HasExitCode   bool
	ExitCode      int
	Failure       string
}

type Command string

const (
	Pause    Command = "pause"
	Continue Command = "continue"
	Next     Command = "next"
	StepIn   Command = "stepIn"
	StepOut  Command = "stepOut"
)

var (
	ErrClosed    = errors.New("DAP session is closed")
	ErrBusy      = errors.New("DAP session is busy")
	ErrState     = errors.New("DAP command is unavailable in the current state")
	ErrStaleStop = errors.New("DAP result belongs to an earlier stop")
)

type wireMessage struct {
	Seq        int             `json:"seq"`
	Type       string          `json:"type"`
	Command    string          `json:"command,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
	Event      string          `json:"event,omitempty"`
	RequestSeq int             `json:"request_seq,omitempty"`
	Success    *bool           `json:"success,omitempty"`
	Message    string          `json:"message,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
}

type wireSource struct {
	Path string `json:"path"`
}

type wireBreakpoint struct {
	ID       *int        `json:"id"`
	Verified bool        `json:"verified"`
	Message  string      `json:"message"`
	Source   *wireSource `json:"source"`
	Line     int         `json:"line"`
}

func (w wireBreakpoint) breakpoint(path string, line int) Breakpoint {
	bp := Breakpoint{Path: path, RequestedPath: path, RequestedLine: line, Line: line, Verified: w.Verified, Message: bounded(w.Message, 512)}
	if w.Source != nil && w.Source.Path != "" {
		bp.Path = w.Source.Path
	}
	if w.Line > 0 {
		bp.Line = w.Line
	}
	if w.ID != nil {
		bp.ID, bp.HasID = *w.ID, true
	}
	return bp
}

type packet struct {
	message wireMessage
	err     error
}

func readWire(r *bufio.Reader) (wireMessage, error) {
	body, err := stdioframe.Read(r)
	if err != nil {
		return wireMessage{}, err
	}
	var m wireMessage
	if json.Unmarshal(body, &m) != nil || m.Seq < 0 {
		return wireMessage{}, errors.New("invalid DAP message")
	}
	switch m.Type {
	case "request":
		if m.Command != "" && m.Seq > 0 {
			return m, nil
		}
	case "response":
		if m.Command != "" && m.RequestSeq > 0 && m.Success != nil {
			return m, nil
		}
	case "event":
		if m.Event != "" {
			return m, nil
		}
	}
	return wireMessage{}, errors.New("invalid DAP message envelope")
}

func (s *Session) read(stream io.Reader, in chan<- packet, halt <-chan struct{}) {
	r := bufio.NewReaderSize(stream, stdioframe.MaxHeader)
	for {
		m, err := readWire(r)
		select {
		case in <- packet{m, err}:
		case <-halt:
			return
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) write(stream io.Writer, out <-chan []byte, failed chan<- error, halt <-chan struct{}) {
	w := bufio.NewWriterSize(stream, 16<<10)
	for {
		select {
		case body := <-out:
			if err := stdioframe.Write(w, body); err != nil {
				failed <- fmt.Errorf("DAP write: %w", err)
				return
			}
		case <-halt:
			return
		}
	}
}
