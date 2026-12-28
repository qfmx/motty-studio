// Package lsptest is the controllable stdio peer used by Studio integration tests.
// It has no dependencies on the client's framing or document implementation.
package lsptest

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// RunIfChild is called by a dedicated test in the test binary. The peer logs
// inbound frames to a test-owned file so the parent can check ordering and
// inspect shutdown after the stdio channel is gone.
func RunIfChild() {
	if path := os.Getenv("STUDIO_LSP_TEST_LOG"); path != "" {
		if err := run(path, os.Getenv("STUDIO_LSP_TEST_MODE")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(8)
		}
		os.Exit(0) // never mix the testing package's output with LSP
	}
}

type Message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func run(path, mode string) error {
	log, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	r := bufio.NewReader(os.Stdin)
	var previousID json.RawMessage
	for {
		var size int
		if _, err := fmt.Fscanf(r, "Content-Length: %d\r\n\r\n", &size); err != nil {
			return err
		}
		if size <= 0 || size > 32<<20 {
			return errors.New("test peer: invalid frame size")
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(r, body); err != nil {
			return err
		}
		var msg Message
		if err := json.Unmarshal(body, &msg); err != nil {
			return err
		}
		if _, err := log.Write(append(body, '\n')); err != nil {
			return err
		}
		result := json.RawMessage(`null`)
		switch msg.Method {
		case "initialize":
			if mode == "crash-on-start" {
				return errors.New("intentional initialization failure")
			}
			if mode == "full" {
				result = json.RawMessage(`{"capabilities":{"textDocumentSync":1}}`)
			} else {
				result = json.RawMessage(`{"capabilities":{"positionEncoding":"utf-8","textDocumentSync":{"openClose":true,"change":2,"save":{"includeText":true}}}}`)
			}
		case "test/crash":
			return errors.New("intentional crash")
		case "textDocument/completion":
			if mode == "editor" {
				previousID = msg.ID
				continue
			}
		case "test/releaseCompletion":
			if len(previousID) != 0 {
				if err := send(map[string]any{"jsonrpc": "2.0", "id": previousID, "result": msg.Params}); err != nil {
					return err
				}
				previousID = nil
			}
		case "test/wait":
			previousID = msg.ID
			continue
		case "test/publish":
			if err := send(map[string]any{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": msg.Params}); err != nil {
				return err
			}
		case "test/ping":
			result = msg.Params
		case "$/cancelRequest":
			if len(previousID) != 0 && mode != "editor" {
				if err := send(map[string]any{"jsonrpc": "2.0", "id": previousID, "result": "late"}); err != nil {
					return err
				}
			}
		case "shutdown":
			if mode == "hang-on-shutdown" {
				// The server ignores the request and waits for another frame.
				continue
			}
		case "exit":
			return nil
		}
		if len(msg.ID) != 0 {
			if err := send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result}); err != nil {
				return err
			}
		}
	}
}

func send(message any) error {
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(os.Stdout, "Content-Len"); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(os.Stdout, "gth: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	for len(body) > 0 {
		n := min(7, len(body))
		if _, err := os.Stdout.Write(body[:n]); err != nil {
			return err
		}
		body = body[n:]
	}
	return nil
}

// Read returns complete frames from the test log while the child is writing.
func Read(path string) ([]Message, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var msgs []Message
	for rest := string(data); rest != ""; {
		line, tail, complete := strings.Cut(rest, "\n")
		if !complete {
			break
		}
		var msg Message
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			return nil, err
		}
		msgs = append(msgs, msg)
		rest = tail
	}
	return msgs, nil
}
