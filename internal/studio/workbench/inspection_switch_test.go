package workbench

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"motty/internal/studio/dap"
	"motty/internal/studio/delve"
	"motty/internal/studio/stdioframe"
)

func TestInspectionSwitchDropsLateChildren(t *testing.T) {
	layout := DefaultLayout()
	layout.ActiveTool = "debug"
	w, d := openWorkbench(t, layout)
	client, server := net.Pipe()
	if err := server.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	session, err := dap.Start(ctx, client, dap.Config{AdapterID: "fixture", Mode: dap.Launch, Wake: w.files.wake})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	w.debug = debugState{config: &delve.Config{}, session: session, cancel: cancel}
	t.Cleanup(func() {
		server.Close()
		w.CloseDebugger()
	})
	type request struct {
		Seq       int
		Command   string
		Arguments struct{ ThreadID, FrameID, VariablesReference int }
	}
	requests := make(chan []byte, 4)
	go func() {
		defer close(requests)
		r := bufio.NewReaderSize(server, stdioframe.MaxHeader)
		for {
			b, err := stdioframe.Read(r)
			if err != nil {
				return
			}
			select {
			case requests <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	next := func(cmd string) request {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			if err := d.Pump(); err != nil {
				t.Fatal(err)
			}
			select {
			case raw := <-requests:
				var req request
				if err := json.Unmarshal(raw, &req); err != nil || req.Command != cmd {
					t.Fatalf("want %s, received %s", cmd, raw)
				}
				return req
			case <-d.Wakes():
			case <-deadline:
				t.Fatalf("waiting for %s: %s", cmd, w.debugStatus())
			}
		}
	}
	writer := bufio.NewWriter(server)
	send := func(message string) {
		t.Helper()
		if err := stdioframe.Write(writer, []byte(message)); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(req request, body string) {
		t.Helper()
		send(fmt.Sprintf(`{"type":"response","request_seq":%d,"command":%q,"success":true,"body":%s}`, req.Seq, req.Command, body))
	}
	reply(next("initialize"), `{}`)
	reply(next("launch"), `{}`)
	send(`{"type":"event","event":"initialized"}`)
	send(`{"type":"event","event":"stopped","body":{"reason":"pause"}}`)
	reply(next("threads"), `{"threads":[{"id":7,"name":"first"},{"id":9,"name":"second"}]}`)
	trace := next("stackTrace")
	if trace.Arguments.ThreadID != 7 {
		t.Fatal("missing stopped thread should select the first thread")
	}
	reply(trace, `{"stackFrames":[{"id":0,"name":"sum"},{"id":1,"name":"main"}]}`)
	reply(next("scopes"), `{"scopes":[{"name":"Locals","variablesReference":12},{"name":"Globals","expensive":true,"variablesReference":23}]}`)
	stale := next("variables")
	if stale.Arguments.VariablesReference != 12 {
		t.Fatal("expensive scope should not be fetched automatically")
	}
	p := w.debug.inspection
	click(t, d, frameLabel(1, p.frames[1]))
	scopes := next("scopes")
	if scopes.Arguments.FrameID != 1 || len(p.scopes) != 0 {
		t.Fatal("switching frames did not immediately drop the previous scopes")
	}
	reply(scopes, `{"scopes":[{"name":"Locals","variablesReference":12}]}`)
	reply(next("variables"), `{"variables":[{"name":"current","value":"5"}]}`)
	reply(stale, `{"variables":[{"name":"late","value":"2"}]}`)
	waitInspection(t, w, d)
	local(t, p, "current", "5")
	if len(p.scopes[0].children) != 1 {
		t.Fatal("a previous frame wrote to the new frame's tree")
	}
	click(t, d, "Goroutine")
	click(t, d, threadLabel(p.threads[1]))
	if p.thread.ID != 9 {
		t.Fatalf("goroutine selection did not change: %+v", p.thread)
	}
	trace = next("stackTrace")
	if trace.Arguments.ThreadID != 9 || p.frame() != nil || len(p.scopes) != 0 {
		t.Fatal("switching threads retained a frame or used the wrong goroutine")
	}
	reply(trace, `{"stackFrames":[{"id":0,"name":"worker"}]}`)
	stale = next("scopes")
	click(t, d, "Step Over")
	step := next("next")
	if step.Arguments.ThreadID != 9 || w.debug.inspection != nil {
		t.Fatal("step did not resume the selected goroutine and clear all handles")
	}
	reply(step, `{}`)
	reply(stale, `{"scopes":[{"name":"Late","variablesReference":1}]}`)
	waitDebug(t, w, d, "running", func() bool { return w.debug.state.Phase == dap.Running })
	if w.debug.inspection != nil {
		t.Fatal("late scope restored paused state")
	}
}
