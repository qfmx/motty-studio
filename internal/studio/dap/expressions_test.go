package dap

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBreakpointNegotiation(t *testing.T) {
	source := SourceBreakpoints{Path: "x.go", Points: []SourceBreakpoint{{Line: 1, LogMessage: "{x}"}, {Line: 2, Condition: "x"}, {Line: 3, Condition: "x", LogMessage: "ok"}, {Line: 4}}}
	s, p := startPair(t, Config{AdapterID: "test", Mode: Launch, Breakpoints: []SourceBreakpoints{source}})
	p.response(p.get("request", "initialize"), `{"supportsConditionalBreakpoints":true}`)
	launch := p.get("request", "launch")
	p.event("initialized", "")
	set := p.get("request", "setBreakpoints")
	if string(set.Arguments) != `{"source":{"path":"x.go"},"breakpoints":[{"line":2,"condition":"x"},{"line":4}]}` {
		t.Fatal(string(set.Arguments))
	}
	p.event("capabilities", `{"capabilities":{"supportsLogPoints":true}}`)
	p.response(set, `{"breakpoints":[{"verified":true,"id":20},{"verified":true,"id":40}]}`)
	p.response(launch, "")
	st := waitState(t, s, func(st Snapshot) bool { return st.Configured })
	b := st.Breakpoints
	if !st.Capabilities.ConditionalBreakpoints || !st.Capabilities.LogPoints || len(b) != 4 || !b[0].Unsupported || b[1].ID != 20 || !b[2].Unsupported || b[3].ID != 40 {
		t.Fatal(st)
	}
	p.event("capabilities", `{"capabilities":{"supportsConditionalBreakpoints":false}}`)
	waitState(t, s, func(st Snapshot) bool { return !st.Capabilities.ConditionalBreakpoints })
	done := make(chan error, 1)
	go func() { done <- s.SetBreakpoints(t.Context(), source) }()
	set = p.get("request", "setBreakpoints")
	if string(set.Arguments) != `{"source":{"path":"x.go"},"breakpoints":[{"line":1,"logMessage":"{x}"},{"line":4}]}` {
		t.Fatal(string(set.Arguments))
	}
	p.response(set, `{"breakpoints":[{"verified":true,"id":10},{"verified":false,"message":"bad"}]}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p.event("output", `{"output":"hi","source":{"path":"x.go"},"line":1}`)
	st = waitState(t, s, func(st Snapshot) bool { return len(st.Output) > 0 })
	if st.Output[0].Path != "x.go" || st.Output[0].Line != 1 || st.Breakpoints[3].Message != "bad" {
		t.Fatal(st)
	}
}

func TestExpressionAndLiteralPolicy(t *testing.T) {
	for _, expr := range []string{"a+b", "p.Field[2]", "len(a) > cap(b)", "(*v).x", "s[:3]"} {
		if err := ValidateExpression(expr); err != nil {
			t.Error(expr, err)
		}
	}
	for _, expr := range []string{"", "call foo()", "  dlv + a", "call\t+1", "a = 2", "len(f())", "<-ch", "func(){}()", "p.f()", "cap(a...)"} {
		if ValidateExpression(expr) == nil {
			t.Error(expr)
		}
	}
	for _, tc := range []struct {
		typ, value string
		want       bool
	}{{"int", "7", true}, {"int8", "-128", true}, {"int8", "128", false}, {"uint", "-1", false}, {"float32", "1.25", true}, {"float64", "NaN", false}, {"bool", "true", true}, {"bool", "1", false}, {"string", `"hi"`, false}, {"int", "a+b", false}, {"int", "1 //", false}} {
		v := Variable{Name: "field", Type: tc.typ}
		if v.ValidLiteral(tc.value) != tc.want {
			t.Error(tc)
		}
	}
	for _, v := range []Variable{{Name: "name", Type: "int", ReadOnly: true}, {Name: strings.Repeat("a", 257), Type: "int"}, {Name: "x", Type: "int", Reference: Reference{Ref: 42}}} {
		if v.Writable() {
			t.Fatal(v)
		}
	}
}

func TestEvaluateAndWriteCorrelation(t *testing.T) {
	s, p := runningPair(t, Launch)
	p.event("stopped", `{"reason":"pause","threadId":7}`)
	id := waitState(t, s, func(st Snapshot) bool { return st.Stop != nil }).Stop.ID
	v := Variable{Name: "a", Type: "int"}
	ctx := t.Context()
	if !errors.Is(s.SetVariable(ctx, id, 11, v, "7"), ErrState) {
		t.Fatal("missing capability")
	}
	if _, err := s.Inspect(ctx, id, "setVariable", nil); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		result, err := s.Evaluate(ctx, id, 0, "p", "watch")
		if err == nil && (result.Value != "box" || result.Indexed != 3 || result.Ref != 22) {
			err = errors.New("invalid evaluate result")
		}
		done <- err
	}()
	req := p.get("request", "evaluate")
	if string(req.Arguments) != `{"context":"watch","expression":"p","frameId":0}` {
		t.Fatal(string(req.Arguments))
	}
	p.response(req, `{"result":"box","variablesReference":22,"indexedVariables":3}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p.event("capabilities", `{"capabilities":{"supportsSetVariable":true}}`)
	waitState(t, s, func(st Snapshot) bool { return st.Capabilities.SetVariable })
	deadline, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	go func() { done <- s.SetVariable(deadline, id, 11, v, "7") }()
	req = p.get("request", "setVariable")
	if string(req.Arguments) != `{"name":"a","value":"7","variablesReference":11}` {
		t.Fatal(string(req.Arguments))
	}
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if !errors.Is(s.Control(ctx, Next, 7), ErrBusy) || !errors.Is(s.SetVariable(ctx, id, 11, v, "9"), ErrBusy) {
		t.Fatal("write no longer locked after timeout")
	}
	p.response(req, `{"value":"7"}`)
	p.event("stopped", `{"reason":"step","threadId":7}`)
	next := waitState(t, s, func(st Snapshot) bool { return st.Stop != nil && st.Stop.ID != id }).Stop.ID
	if !errors.Is(s.SetVariable(ctx, id, 11, v, "9"), ErrStaleStop) {
		t.Fatal("old pause accepted")
	}
	go func() { done <- s.SetVariable(ctx, next, 12, v, "8") }()
	p.reject(p.get("request", "setVariable"), "read only")
	if err := <-done; err == nil || !strings.Contains(err.Error(), "read only") {
		t.Fatal(err)
	}
	if !s.IsPaused(next) {
		t.Fatal("rejection ended session")
	}
}

func TestAttachTimeoutRetainsConnectionForRetry(t *testing.T) {
	s, p := startPair(t, Config{AdapterID: "fake", Mode: Attach, StopTimeout: 100 * time.Millisecond})
	p.response(p.get("request", "initialize"), `{"supportTerminateDebuggee":true}`)
	p.response(p.get("request", "attach"), "")
	p.event("initialized", "")
	waitState(t, s, func(st Snapshot) bool { return st.Configured })
	go s.Close(t.Context())
	checkDisconnect(t, p.get("request", "disconnect"), false)
	waitState(t, s, func(st Snapshot) bool { return st.DetachUnknown })
	s.RetryDetach()
	r := p.get("request", "disconnect")
	checkDisconnect(t, r, false)
	p.response(r, "")
	if st := waitDone(t, s); st.Phase != Ended || st.DetachUnknown {
		t.Fatal(st)
	}
}
