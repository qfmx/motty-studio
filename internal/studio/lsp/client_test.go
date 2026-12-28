package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"motty/internal/studio/stdioframe"
)

func clientPair(t *testing.T) (*client, *bufio.Reader, net.Conn) {
	t.Helper()
	near, far := net.Pipe()
	if err := far.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	c := newClient(near, nil)
	t.Cleanup(func() { c.close(ErrClosed); far.Close() })
	return c, bufio.NewReaderSize(far, stdioframe.MaxHeader), far
}

func expectMessage(t *testing.T, r *bufio.Reader, method string) message {
	t.Helper()
	body, err := stdioframe.Read(r)
	if err != nil {
		t.Fatal(err)
	}
	var got message
	if err := json.Unmarshal(body, &got); err != nil || got.Version != "2.0" || got.Method != method {
		t.Fatalf("message = %s, %v, want method %q", body, err, method)
	}
	return got
}

func sendMessage(t *testing.T, w io.Writer, m message) {
	t.Helper()
	m.Version = "2.0"
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := stdioframe.Write(bufio.NewWriter(w), body); err != nil {
		t.Fatal(err)
	}
}

func TestClientMatchesOutOfOrderResponsesAndServerRequests(t *testing.T) {
	c, server, out := clientPair(t)
	type outcome struct {
		value string
		err   error
	}
	call := func(method string) <-chan outcome {
		ch := make(chan outcome, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			value, err := c.call(ctx, method, nil)
			ch <- outcome{string(value), err}
		}()
		return ch
	}
	one := call("one")
	first := expectMessage(t, server, "one")
	two := call("two")
	second := expectMessage(t, server, "two")
	sendMessage(t, out, message{ID: json.RawMessage(`"server-1"`), Method: "workspace/applyEdit"})
	reply := expectMessage(t, server, "")
	if string(reply.ID) != `"server-1"` || reply.Error == nil || reply.Error.Code != -32601 {
		t.Fatalf("unadvertised server request got %+v", reply)
	}
	sendMessage(t, out, message{ID: second.ID, Result: json.RawMessage(`"second"`)})
	sendMessage(t, out, message{ID: first.ID, Result: json.RawMessage(`"first"`)})
	if result := <-one; result.err != nil || result.value != `"first"` {
		t.Fatal(result)
	}
	if result := <-two; result.err != nil || result.value != `"second"` {
		t.Fatal(result)
	}
}

func TestClientCancelsIgnoresLateResponseAndFailsPendingOnEOF(t *testing.T) {
	c, server, out := clientPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.call(ctx, "slow", nil); done <- err }()
	slow := expectMessage(t, server, "slow")
	cancel()
	note := expectMessage(t, server, "$/cancelRequest")
	if string(note.Params) != fmt.Sprintf(`{"id":%s}`, slow.ID) || !errors.Is(<-done, context.Canceled) {
		t.Fatalf("wrong request canceled: %s", note.Params)
	}
	sendMessage(t, out, message{ID: slow.ID, Result: json.RawMessage(`"late"`)})
	go func() { _, err := c.call(context.Background(), "next", nil); done <- err }()
	expectMessage(t, server, "next")
	out.Close()
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("pending request got %v after EOF", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pending request waited after EOF")
	}
}
