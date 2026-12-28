package dap

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestInspectionPages(t *testing.T) {
	s, p := startPair(t, Config{AdapterID: "fake", Mode: Launch})
	init := p.get("request", "initialize")
	var caps struct{ SupportsVariableType, SupportsVariablePaging bool }
	if json.Unmarshal(init.Arguments, &caps) != nil || !caps.SupportsVariableType || !caps.SupportsVariablePaging {
		t.Fatalf("missing client capabilities: %s", init.Arguments)
	}
	p.response(init, `{"supportsDelayedStackTraceLoading":true}`)
	p.response(p.get("request", "launch"), "")
	p.event("initialized", "")
	p.event("stopped", `{"reason":"breakpoint","threadId":9}`)
	id := waitState(t, s, func(v Snapshot) bool { return v.Configured && v.Stop != nil }).Stop.ID
	ctx := t.Context()
	done := make(chan error, 1)
	go func() {
		frames, err := s.StackTrace(ctx, id, 9, 0)
		if err == nil && (frames.Next != 1 || len(frames.Items) != 1 || frames.Items[0].ID != 0) {
			err = errors.New("lost frame zero or the next offset")
		}
		if err == nil {
			frames, err = s.StackTrace(ctx, id, 9, frames.Next)
			if err == nil && (frames.Next != 0 || frames.Truncated || len(frames.Items) != 1) {
				err = errors.New("last stack page marked incomplete")
			}
		}
		done <- err
	}()
	first := p.get("request", "stackTrace")
	if string(first.Arguments) != `{"levels":32,"startFrame":0,"threadId":9}` {
		t.Fatalf("initial stack query: %s", first.Arguments)
	}
	p.response(first, `{"stackFrames":[{"id":0,"name":"sum"}],"totalFrames":2}`)
	second := p.get("request", "stackTrace")
	if !strings.Contains(string(second.Arguments), `"startFrame":1`) {
		t.Fatalf("second stack query: %s", second.Arguments)
	}
	p.response(second, `{"stackFrames":[{"id":42,"name":"main"}],"totalFrames":2}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	go func() {
		vars, err := s.Variables(ctx, id, Reference{Ref: 78, Named: 1, Indexed: 33}, 0)
		if err == nil && (len(vars.Items) != 3 || vars.Items[0].Name != "len()" || vars.Next != 33) {
			err = errors.New("metadata or map entries changed the logical paging offset")
		}
		done <- err
	}()
	named := p.get("request", "variables")
	if string(named.Arguments) != `{"count":1,"filter":"named","start":0,"variablesReference":78}` {
		t.Fatalf("metadata: %s", named.Arguments)
	}
	p.response(named, `{"variables":[{"name":"len()","value":"33"}]}`)
	indexed := p.get("request", "variables")
	if string(indexed.Arguments) != `{"count":32,"filter":"indexed","start":0,"variablesReference":78}` {
		t.Fatalf("map entries: %s", indexed.Arguments)
	}
	p.response(indexed, `{"variables":[{"name":"key","value":"k"},{"name":"value","value":"v"}]}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	go func() {
		_, err := s.Scopes(ctx, id, 0)
		done <- err
	}()
	req := p.get("request", "scopes")
	if string(req.Arguments) != `{"frameId":0}` {
		t.Fatalf("scope query: %s", req.Arguments)
	}
	p.response(req, `{"scopes":[{"name":"Locals","variablesReference":-1}]}`)
	if err := <-done; err == nil || !s.IsPaused(id) {
		t.Fatal("invalid scope must fail only its inspection")
	}
}

func TestUnpagedInspectionAndInvalidation(t *testing.T) {
	s, p := runningPair(t, Launch)
	p.event("stopped", `{"reason":"pause"}`)
	id := waitState(t, s, func(v Snapshot) bool { return v.Stop != nil }).Stop.ID
	ctx := t.Context()
	done := make(chan error, 1)
	go func() {
		_, err := s.StackTrace(ctx, id, 7, 0)
		done <- err
	}()
	req := p.get("request", "stackTrace")
	if string(req.Arguments) != `{"threadId":7}` {
		t.Fatalf("paging without adapter support: %s", req.Arguments)
	}
	p.response(req, `{"stackFrames":[]}`)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	go func() {
		_, err := s.Variables(ctx, id, Reference{Ref: 6}, 0)
		done <- err
	}()
	vars := p.get("request", "variables")
	if string(vars.Arguments) != `{"variablesReference":6}` {
		t.Fatalf("uncounted scope must be unfiltered: %s", vars.Arguments)
	}
	p.event("continued", `{"threadId":7}`)
	p.response(p.get("request", "cancel"), "")
	p.event("stopped", `{"reason":"step","threadId":7}`)
	p.response(vars, `{"variables":[{"name":"late","value":"5"}]}`)
	if err := <-done; !errors.Is(err, ErrStaleStop) {
		t.Fatalf("late variable reply = %v", err)
	}
}
