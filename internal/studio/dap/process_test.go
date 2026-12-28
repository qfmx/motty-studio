package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"motty/internal/studio/stdioframe"
)

// Run the test binary as a real stdio adapter, with stdout reserved for DAP.
func TestDAPAdapterChild(t *testing.T) {
	if os.Getenv("STUDIO_DAP_TEST_CHILD") != "1" {
		return
	}
	r, w := bufio.NewReaderSize(os.Stdin, stdioframe.MaxHeader), bufio.NewWriter(os.Stdout)
	seq := 0
	send := func(message any) {
		body, err := json.Marshal(message)
		if err != nil || stdioframe.Write(w, body) != nil {
			os.Exit(2)
		}
	}
	for {
		msg, err := readWire(r)
		if err != nil {
			os.Exit(3)
		}
		if msg.Command == "disconnect" {
			// Keep the process alive and deliberately ignore disconnect. The
			// owning Session must force close and reap it after its deadline.
			continue
		}
		seq++
		send(map[string]any{"seq": seq, "type": "response", "request_seq": msg.Seq, "command": msg.Command, "success": true})
		if msg.Command == "launch" {
			seq++
			send(map[string]any{"seq": seq, "type": "event", "event": "initialized"})
			seq++
			send(map[string]any{"seq": seq, "type": "event", "event": "output", "body": map[string]string{"output": fmt.Sprintf("adapter pid %d", os.Getpid())}})
		}
	}
}

func TestCloseReapsUnresponsiveStdioAdapter(t *testing.T) {
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s, err := StartAdapter(ctx, Adapter{
		Command: command, Dir: t.TempDir(), Args: []string{"-test.run=^TestDAPAdapterChild$"}, Env: []string{"STUDIO_DAP_TEST_CHILD=1"},
	}, Config{AdapterID: "fixture", Mode: Launch, StopTimeout: 120 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, release := context.WithTimeout(context.Background(), 3*time.Second)
		defer release()
		if err := s.Close(cleanup); err != nil {
			t.Error(err)
		}
	})
	waitState(t, s, func(state Snapshot) bool {
		return state.Phase == Running && len(state.Output) == 1 && strings.HasPrefix(state.Output[0].Text, "adapter pid ")
	})
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	// Done is closed only after the owned process has been reaped and both
	// transport goroutines stopped. No signal is sent to any unrelated target.
	if final := s.Snapshot(); final.Phase != Failed || !strings.Contains(final.Failure, "disconnect timed out") {
		t.Fatalf("force-close result = %+v", final)
	}
}
