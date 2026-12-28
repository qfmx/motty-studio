package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

type peer struct {
	t    *testing.T
	conn net.Conn
	read *bufio.Reader
	seq  int
}

func startPair(t *testing.T, config Config) (*Session, *peer) {
	t.Helper()
	client, server := net.Pipe()
	if err := server.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	s, err := Start(context.Background(), client, config)
	if err != nil {
		client.Close()
		server.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		server.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return s, &peer{t: t, conn: server, read: bufio.NewReaderSize(server, 8192)}
}

func (p *peer) get(kind, command string) wireMessage {
	p.t.Helper()
	msg, err := readWire(p.read)
	if err != nil || msg.Type != kind || msg.Command != command {
		p.t.Fatalf("want %s %s, got %+v (%v)", kind, command, msg, err)
	}
	return msg
}

func (p *peer) send(message string) {
	p.t.Helper()
	// Deliberately split both the header and body without using the client writer.
	for _, part := range []string{"Content-Len", fmt.Sprintf("gth: %d\r\n\r\n", len(message)), message[:len(message)/2], message[len(message)/2:]} {
		if _, err := io.WriteString(p.conn, part); err != nil {
			p.t.Fatal(err)
		}
	}
}

func (p *peer) response(req wireMessage, body string) {
	p.t.Helper()
	p.seq++
	if body != "" {
		body = `,"body":` + body
	}
	p.send(fmt.Sprintf(`{"seq":%d,"type":"response","request_seq":%d,"command":%q,"success":true%s}`, p.seq, req.Seq, req.Command, body))
}

func (p *peer) reject(req wireMessage, reason string) {
	p.t.Helper()
	p.seq++
	p.send(fmt.Sprintf(`{"seq":%d,"type":"response","request_seq":%d,"command":%q,"success":false,"message":%q}`, p.seq, req.Seq, req.Command, reason))
}

func (p *peer) event(name, body string) {
	p.t.Helper()
	p.seq++
	if body != "" {
		body = `,"body":` + body
	}
	p.send(fmt.Sprintf(`{"seq":%d,"type":"event","event":%q%s}`, p.seq, name, body))
}

func waitState(t *testing.T, s *Session, condition func(Snapshot) bool) Snapshot {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		state := s.Snapshot()
		if condition(state) {
			return state
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("unexpected session state: %+v", state)
		}
		time.Sleep(time.Millisecond)
	}
}

func waitDone(t *testing.T, s *Session) Snapshot {
	t.Helper()
	select {
	case <-s.Done():
		return s.Snapshot()
	case <-time.After(4 * time.Second):
		t.Fatal("DAP workers did not close")
		return Snapshot{}
	}
}

func startControl(s *Session, command Command) <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.Control(context.Background(), command, 7) }()
	return done
}

func checkDisconnect(t *testing.T, request wireMessage, terminate bool) {
	t.Helper()
	var args map[string]bool
	if err := json.Unmarshal(request.Arguments, &args); err != nil {
		t.Fatal(err)
	}
	if got, ok := args["terminateDebuggee"]; !ok || got != terminate {
		t.Fatalf("disconnect arguments = %s", request.Arguments)
	}
}

func pointsAt(lines ...int) []SourceBreakpoint {
	points := make([]SourceBreakpoint, len(lines))
	for i, line := range lines {
		points[i].Line = line
	}
	return points
}

func TestLaunchConfigurationPrecedesLaunchResponse(t *testing.T) {
	s, p := startPair(t, Config{AdapterID: "fake", Mode: Launch,
		Arguments: json.RawMessage(`{"program":"fixture"}`), Breakpoints: []SourceBreakpoints{
			{Path: "中文 main.go", Points: pointsAt(8, 3, 8)}, {Path: "empty.go"},
		}})
	init := p.get("request", "initialize")
	if !strings.Contains(string(init.Arguments), `"linesStartAt1":true`) {
		t.Fatalf("wrong initialize arguments: %s", init.Arguments)
	}
	p.response(init, `{"supportsConfigurationDoneRequest":true,"supportTerminateDebuggee":true}`)
	launch := p.get("request", "launch")
	if string(launch.Arguments) != `{"program":"fixture"}` {
		t.Fatalf("launch args = %s", launch.Arguments)
	}
	p.event("initialized", "")
	bp := p.get("request", "setBreakpoints")
	if string(bp.Arguments) != `{"source":{"path":"中文 main.go"},"breakpoints":[{"line":3},{"line":8}]}` {
		t.Fatalf("did not send full sorted set: %s", bp.Arguments)
	}
	p.response(bp, `{"breakpoints":[{"id":10,"verified":true,"line":4},{"id":11,"verified":false,"message":"no code"}]}`)
	empty := p.get("request", "setBreakpoints")
	if !strings.Contains(string(empty.Arguments), `"breakpoints":[]`) {
		t.Fatal("an empty breakpoint set must clear the source")
	}
	p.response(empty, `{"breakpoints":[]}`)
	configured := p.get("request", "configurationDone")
	p.event("stopped", `{"reason":"breakpoint","threadId":7,"allThreadsStopped":true,"hitBreakpointIds":[10]}`)
	waiting := waitState(t, s, func(state Snapshot) bool { return state.Phase == Paused })
	if waiting.Configured || waiting.Stop.ThreadID != 7 || waiting.Breakpoints[0].RequestedLine != 3 ||
		waiting.Breakpoints[0].Line != 4 || !waiting.Breakpoints[0].Verified || waiting.Breakpoints[1].Verified {
		t.Fatalf("incorrect early stop and breakpoint results: %+v", waiting)
	}
	p.response(configured, "")
	p.response(launch, "")
	ready := waitState(t, s, func(state Snapshot) bool { return state.Configured })
	if ready.Phase != Paused || ready.Stop.ID != waiting.Stop.ID {
		t.Fatal("late launch acknowledgement lost the stop")
	}
	p.event("breakpoint", `{"reason":"changed","breakpoint":{"id":11,"verified":true,"line":9}}`)
	p.event("output", `{"category":"stdout","output":"你好🙂\n"}`)
	p.event("exited", `{"exitCode":17}`)
	p.event("terminated", "")
	disconnect := p.get("request", "disconnect")
	checkDisconnect(t, disconnect, false)
	p.response(disconnect, "")
	final := waitDone(t, s)
	if final.Phase != Ended || !final.HasExitCode || final.ExitCode != 17 || final.Stop != nil ||
		len(final.Output) != 1 || final.Output[0].Text != "你好🙂\n" || final.Breakpoints[1].Line != 9 || !final.Breakpoints[1].Verified {
		t.Fatalf("lost exit/output/breakpoint state: %+v", final)
	}
}

func TestReplaceBreakpointsAcrossStops(t *testing.T) {
	s, p := startPair(t, Config{AdapterID: "fake", Mode: Launch, Breakpoints: []SourceBreakpoints{
		{Path: "a.go", Points: pointsAt(4)}, {Path: "b.go", Points: pointsAt(5)},
	}})
	p.response(p.get("request", "initialize"), "")
	p.response(p.get("request", "launch"), "")
	p.event("initialized", "")
	p.response(p.get("request", "setBreakpoints"), `{"breakpoints":[{"id":1,"verified":true}]}`)
	p.response(p.get("request", "setBreakpoints"), `{"breakpoints":[{"id":2,"verified":true}]}`)
	waitState(t, s, func(state Snapshot) bool { return state.Configured })
	update := func(lines ...int) <-chan error {
		done := make(chan error, 1)
		go func() {
			done <- s.SetBreakpoints(t.Context(), SourceBreakpoints{Path: "a.go", Points: pointsAt(lines...)})
		}()
		return done
	}
	done := update(8, 2, 2)
	req := p.get("request", "setBreakpoints")
	if !strings.Contains(string(req.Arguments), `"breakpoints":[{"line":2},{"line":8}]`) {
		t.Fatalf("replacement set = %s", req.Arguments)
	}
	p.event("stopped", `{"reason":"breakpoint","threadId":7}`)
	if err := <-update(3); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent replacement: %v", err)
	}
	p.response(req, `{"breakpoints":[{"verified":true,"line":3},{"verified":false}]}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot().Breakpoints; len(got) != 3 || got[0].RequestedLine != 2 || got[0].Line != 3 || got[1].Verified || got[2].ID != 2 {
		t.Fatalf("incorrect replacements: %+v", got)
	}
	done = update()
	req = p.get("request", "setBreakpoints")
	if !strings.Contains(string(req.Arguments), `"breakpoints":[]`) {
		t.Fatalf("empty replacement = %s", req.Arguments)
	}
	p.event("continued", `{"threadId":7}`)
	p.response(req, `{"breakpoints":[]}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot().Breakpoints; len(got) != 1 || got[0].Path != "b.go" {
		t.Fatalf("clear changed other source: %+v", got)
	}
}

func runningPair(t *testing.T, mode Mode) (*Session, *peer) {
	t.Helper()
	s, p := startPair(t, Config{AdapterID: "fake", Mode: mode})
	init := p.get("request", "initialize")
	p.event("initialized", "") // also support adapters that send it early
	p.response(init, `{"supportTerminateDebuggee":true,"supportsCancelRequest":true}`)
	start := p.get("request", string(mode))
	p.response(start, "")
	waitState(t, s, func(state Snapshot) bool { return state.Phase == Running })
	return s, p
}

func TestPauseContinueAndStepRespectEventOrdering(t *testing.T) {
	s, p := runningPair(t, Launch)
	if err := s.Control(context.Background(), Continue, 7); !errors.Is(err, ErrState) {
		t.Fatalf("continue while running = %v", err)
	}
	paused := startControl(s, Pause)
	pause := p.get("request", "pause")
	p.response(pause, "")
	if err := <-paused; err != nil || s.Snapshot().Phase != Running {
		t.Fatal("pause acknowledgement without stopped event changed the phase")
	}
	p.event("stopped", `{"reason":"pause","threadId":7}`)
	initial := waitState(t, s, func(state Snapshot) bool { return state.Phase == Paused })
	resumed := startControl(s, Continue)
	resume := p.get("request", "continue")
	p.event("continued", `{"threadId":7,"allThreadsContinued":true}`)
	p.event("stopped", `{"reason":"breakpoint","threadId":7}`)
	p.response(resume, `{"allThreadsContinued":true}`)
	if err := <-resumed; err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot(); got.Phase != Paused || got.Stop.ID <= initial.Stop.ID {
		t.Fatalf("old continue response erased a new stop: %+v", got)
	}
	if err := s.ControlAt(t.Context(), Next, 7, initial.Stop.ID); !errors.Is(err, ErrStaleStop) {
		t.Fatalf("step queued before a newer pause = %v", err)
	}
	stepped := startControl(s, Next)
	p.response(p.get("request", "next"), "")
	if err := <-stepped; err != nil || s.Snapshot().Phase != Running {
		t.Fatal("step acknowledgement didn't resume without continued event")
	}
	closing := make(chan error, 1)
	go func() { closing <- s.Close(context.Background()) }()
	disconnect := p.get("request", "disconnect")
	checkDisconnect(t, disconnect, true)
	p.response(disconnect, "")
	if err := <-closing; err != nil || s.Snapshot().Phase != Ended {
		t.Fatalf("close = %v, %+v", err, s.Snapshot())
	}
}

func TestContinueInvalidatesPendingInspectionAndIgnoresLateReply(t *testing.T) {
	s, p := runningPair(t, Attach)
	p.event("stopped", `{"reason":"pause","threadId":7}`)
	old := waitState(t, s, func(state Snapshot) bool { return state.Phase == Paused }).Stop.ID
	done := make(chan error, 1)
	go func() {
		_, err := s.Inspect(context.Background(), old, "variables", map[string]int{"variablesReference": 123})
		done <- err
	}()
	vars := p.get("request", "variables")
	p.event("continued", `{"threadId":7}`)
	cancel := p.get("request", "cancel")
	if string(cancel.Arguments) != fmt.Sprintf(`{"requestId":%d}`, vars.Seq) {
		t.Fatalf("wrong cancel request: %s", cancel.Arguments)
	}
	p.response(cancel, "")
	p.response(vars, `{"variables":[{"name":"old"}]}`)
	if err := <-done; !errors.Is(err, ErrStaleStop) || s.IsPaused(old) {
		t.Fatalf("old variable request = %v", err)
	}
	p.event("stopped", `{"reason":"step"}`)
	latest := waitState(t, s, func(state Snapshot) bool { return state.Stop != nil && state.Stop.ID > old })
	if latest.Stop.HasThread {
		t.Fatal("absent threadId retained the previous stop's thread")
	}
	if _, err := s.Inspect(context.Background(), old, "threads", nil); !errors.Is(err, ErrStaleStop) {
		t.Fatalf("old stop token = %v", err)
	}
	go s.Close(context.Background())
	disconnect := p.get("request", "disconnect")
	checkDisconnect(t, disconnect, false)
	p.response(disconnect, "")
	waitDone(t, s)
}

func TestUnsupportedReverseRequestAndStartupFailure(t *testing.T) {
	s, p := startPair(t, Config{AdapterID: "fake", Mode: Launch})
	p.response(p.get("request", "initialize"), "{}")
	launch := p.get("request", "launch")
	p.send(`{"seq":24,"type":"request","command":"runInTerminal","arguments":{"args":["not-a-command"]}}`)
	refused := p.get("response", "runInTerminal")
	if *refused.Success || refused.RequestSeq != 24 {
		t.Fatalf("reverse terminal request was not rejected: %+v", refused)
	}
	p.reject(launch, "fixture launch failed")
	disconnect := p.get("request", "disconnect")
	if len(disconnect.Arguments) != 0 {
		t.Fatalf("legacy adapter should use DAP disconnect defaults: %s", disconnect.Arguments)
	}
	p.response(disconnect, "")
	if got := waitDone(t, s); got.Phase != Failed || !strings.Contains(got.Failure, "fixture launch failed") {
		t.Fatalf("loss of failure reason: %+v", got)
	}
}

func TestCallerCancelDoesNotLoseAConfirmedResume(t *testing.T) {
	s, p := runningPair(t, Launch)
	p.event("stopped", `{"reason":"pause","threadId":7}`)
	waitState(t, s, func(state Snapshot) bool { return state.Phase == Paused })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- s.Control(ctx, Continue, 7) }()
	resume := p.get("request", "continue")
	cancel()
	p.response(p.get("request", "cancel"), "")
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	p.response(resume, `{"allThreadsContinued":true}`)
	waitState(t, s, func(state Snapshot) bool { return state.Phase == Running })
}

func TestCancelPendingLaunchOnlyAbortsOwnedLaunch(t *testing.T) {
	for _, mode := range []Mode{Launch, Attach} {
		t.Run(string(mode), func(t *testing.T) {
			s, peer := startPair(t, Config{AdapterID: "blocking", Mode: mode, AbortPendingLaunch: true})
			peer.response(peer.get("request", "initialize"), `{"supportTerminateDebuggee":true}`)
			peer.get("request", string(mode))
			go s.Close(context.Background())
			if mode == Attach {
				disconnect := peer.get("request", "disconnect")
				checkDisconnect(t, disconnect, false)
				peer.response(disconnect, "")
			}
			if final := waitDone(t, s); final.Phase != Ended || final.Configured {
				t.Fatalf("canceled startup: %+v", final)
			}
		})
	}
}

func TestStartupDeadlineAndBrokenTransport(t *testing.T) {
	t.Run("unresponsive initialize", func(t *testing.T) {
		s, p := startPair(t, Config{AdapterID: "fake", Mode: Launch, StartTimeout: 80 * time.Millisecond})
		p.get("request", "initialize")
		final := waitDone(t, s)
		if final.Phase != Failed || !strings.Contains(final.Failure, "startup timed out") {
			t.Fatalf("startup timeout = %+v", final)
		}
	})
	t.Run("abrupt EOF", func(t *testing.T) {
		s, p := runningPair(t, Attach)
		p.conn.Close()
		if final := waitDone(t, s); final.Phase != Failed || !strings.Contains(final.Failure, "connection lost") {
			t.Fatalf("abrupt EOF = %+v", final)
		}
	})
}

func TestDynamicBreakpointSourcesAndAdapterEvents(t *testing.T) {
	s, p := runningPair(t, Launch)
	if err := s.SetBreakpoints(t.Context(), SourceBreakpoints{Points: pointsAt(2)}); !errors.Is(err, ErrState) {
		t.Fatalf("empty path: %v", err)
	}
	update := func(path string, points []SourceBreakpoint, body string) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- s.SetBreakpoints(t.Context(), SourceBreakpoints{Path: path, Points: points}) }()
		req := p.get("request", "setBreakpoints")
		if !strings.Contains(string(req.Arguments), `"path":"`+path+`"`) {
			t.Fatal(string(req.Arguments))
		}
		if path == "b.go" && len(points) > 0 {
			p.event("breakpoint", `{"reason":"new","breakpoint":{"id":30,"verified":true}}`)
		}
		p.response(req, body)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	update("a.go", pointsAt(2), `{"breakpoints":[{"id":10,"verified":true,"source":{"path":"b.go"},"line":3}]}`)
	p.event("breakpoint", `{"reason":"new","breakpoint":{"id":20,"verified":true}}`)
	update("b.go", pointsAt(2), `{"breakpoints":[{"id":30,"verified":true}]}`)
	p.event("breakpoint", `{"reason":"changed","breakpoint":{"id":10,"verified":true,"line":4}}`)
	state := waitState(t, s, func(state Snapshot) bool { return state.Breakpoints[0].Line == 4 })
	if len(state.Breakpoints) != 3 || state.Breakpoints[0].RequestedPath != "a.go" || state.Breakpoints[0].Path != "b.go" {
		t.Fatal(state.Breakpoints)
	}
	update("a.go", nil, `{"breakpoints":[]}`)
	got := s.Snapshot().Breakpoints
	if len(got) != 2 || got[0].ID != 20 || got[1].ID != 30 || got[1].RequestedPath != "b.go" {
		t.Fatal(got)
	}
	update("b.go", nil, `{"breakpoints":[]}`)
	if got := s.Snapshot().Breakpoints; len(got) != 1 || got[0].ID != 20 {
		t.Fatal(got)
	}
}

func TestBreakpointDefinitionsAreDetached(t *testing.T) {
	src := SourceBreakpoints{Path: "a.go", Points: []SourceBreakpoint{{Line: 3, Condition: "x > 0"}, {Line: 1, LogMessage: "{x}"}}}
	cfg, err := prepare(Config{Mode: Launch, AdapterID: "test", Breakpoints: []SourceBreakpoints{src}})
	if err != nil {
		t.Fatal(err)
	}
	src.Points[0].Line = 10
	args, err := json.Marshal(breakpointArgs(cfg.Breakpoints[0]))
	if err != nil || string(args) != `{"source":{"path":"a.go"},"breakpoints":[{"line":1,"logMessage":"{x}"},{"line":3,"condition":"x \u003e 0"}]}` {
		t.Fatalf("%s: %v", args, err)
	}
	if _, err := normalizePoints([]SourceBreakpoint{{Line: 2}, {Line: 2, Condition: "x"}}); err == nil {
		t.Fatal("conflicting definitions accepted")
	}
}

func TestDynamicSourceLimitAndMalformedReply(t *testing.T) {
	s, p := runningPair(t, Launch)
	points := make([]SourceBreakpoint, MaxBreakpoints+1)
	for i := range points {
		points[i].Line = i + 1
	}
	if err := s.SetBreakpoints(t.Context(), SourceBreakpoints{Path: "large.go", Points: points}); err == nil {
		t.Fatal("exceeded breakpoint limit")
	}
	done := make(chan error, 1)
	go func() { done <- s.SetBreakpoints(t.Context(), SourceBreakpoints{Path: "new.go", Points: pointsAt(7)}) }()
	p.response(p.get("request", "setBreakpoints"), `{"breakpoints":[]}`)
	if err := <-done; err == nil {
		t.Fatal("accepted mismatched response")
	}
	if got := s.Snapshot().Breakpoints; len(got) != 0 {
		t.Fatal(got)
	}
}
