// Package lsp implements Studio's local, stdio Language Server Protocol client.
package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"motty/internal/studio/stdioframe"
)

var (
	ErrClosed = errors.New("LSP transport closed")
	ErrBusy   = errors.New("LSP transport queue is full")
)

// ResponseError is the JSON-RPC error returned for a request.
type ResponseError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *ResponseError) Error() string { return fmt.Sprintf("LSP error %d: %s", e.Code, e.Message) }

type message struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *ResponseError  `json:"error,omitempty"`
}

type output struct {
	body []byte
	ack  chan struct{} // used for ordered synchronization and graceful exit
}

const maxPending = 32

type client struct {
	stream io.ReadWriteCloser
	out    chan output
	done   chan struct{}
	onNote func(string, json.RawMessage) // runs on the reader; must not block

	mu      sync.Mutex
	failure error
	lastID  int64
	pending map[int64]chan message
}

func newClient(stream io.ReadWriteCloser, onNote func(string, json.RawMessage)) *client {
	c := &client{stream: stream, out: make(chan output, maxPending), done: make(chan struct{}),
		onNote: onNote, pending: make(map[int64]chan message)}
	go c.read()
	go c.write()
	return c
}

func (c *client) close(err error) {
	c.mu.Lock()
	if c.failure != nil {
		c.mu.Unlock()
		return
	}
	c.failure = err
	close(c.done)
	c.mu.Unlock()
	_ = c.stream.Close()
}

func (c *client) err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failure
}

func (c *client) send(msg message, ack chan struct{}) error {
	msg.Version = "2.0"
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if len(body) > stdioframe.MaxBody {
		return errors.New("LSP message exceeds the size limit")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure != nil {
		return c.failure
	}
	select {
	case c.out <- output{body, ack}:
		return nil
	default:
		return ErrBusy
	}
}

func (c *client) notify(ctx context.Context, method string, params any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := marshalParams(params)
	if err != nil {
		return err
	}
	ack := make(chan struct{})
	if err := c.send(message{Method: method, Params: body}, ack); err != nil {
		return err
	}
	select {
	case <-ack:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.err()
	}
}

func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	return json.Marshal(params)
}

func (c *client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	body, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.failure != nil {
		err := c.failure
		c.mu.Unlock()
		return nil, err
	}
	if len(c.pending) >= maxPending {
		c.mu.Unlock()
		return nil, ErrBusy
	}
	c.lastID++
	id := c.lastID
	reply := make(chan message, 1)
	c.pending[id] = reply
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	if err := c.send(message{ID: fmt.Appendf(nil, "%d", id), Method: method, Params: body}, nil); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		// TCP/stdio ordering puts cancellation after the request. If the
		// writer can't even queue it, fail the connection rather than leak work.
		if err := c.send(message{Method: "$/cancelRequest", Params: fmt.Appendf(nil, `{"id":%d}`, id)}, nil); errors.Is(err, ErrBusy) {
			c.close(err)
		}
		return nil, ctx.Err()
	case <-c.done:
		return nil, c.err()
	case m := <-reply:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if m.Error != nil {
			return nil, m.Error
		}
		return m.Result, nil
	}
}

func (c *client) write() {
	w := bufio.NewWriterSize(c.stream, 16<<10)
	for {
		select {
		case <-c.done:
			return
		case out := <-c.out:
			if err := stdioframe.Write(w, out.body); err != nil {
				c.close(fmt.Errorf("write LSP: %w", err))
				return
			}
			if out.ack != nil {
				close(out.ack)
			}
		}
	}
}

func (c *client) read() {
	r := bufio.NewReaderSize(c.stream, stdioframe.MaxHeader)
	for {
		body, err := stdioframe.Read(r)
		if err == nil {
			err = c.receive(body)
		}
		if err != nil {
			c.close(fmt.Errorf("read LSP: %w", err))
			return
		}
	}
}

func (c *client) receive(body []byte) error {
	var m message
	if err := json.Unmarshal(body, &m); err != nil || m.Version != "2.0" {
		return errors.New("invalid LSP JSON-RPC message")
	}
	if m.Method != "" {
		if len(m.Result) != 0 || m.Error != nil {
			return errors.New("LSP request contains a response")
		}
		if len(m.ID) != 0 {
			// No server-initiated commands are advertised. Do not run edits,
			// tools or other actions at the request of a child process.
			if !validRequestID(m.ID) {
				return errors.New("invalid LSP request ID")
			}
			return c.send(message{ID: m.ID, Error: &ResponseError{Code: -32601, Message: "Method not supported"}}, nil)
		}
		if c.onNote != nil {
			c.onNote(m.Method, m.Params)
		}
		return nil
	}
	if (len(m.Result) == 0) == (m.Error == nil) || len(m.ID) == 0 {
		return errors.New("invalid LSP response")
	}
	var id int64
	if bytes.Equal(m.ID, []byte("null")) || json.Unmarshal(m.ID, &id) != nil {
		return nil // not one of our numeric IDs
	}
	c.mu.Lock()
	if reply := c.pending[id]; reply != nil {
		delete(c.pending, id)
		reply <- m
	}
	c.mu.Unlock()
	return nil
}

func validRequestID(id json.RawMessage) bool {
	if len(id) != 0 && id[0] == '"' {
		return true
	}
	var number int64
	return !bytes.Equal(id, []byte("null")) && json.Unmarshal(id, &number) == nil
}
