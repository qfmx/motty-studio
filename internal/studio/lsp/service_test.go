package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"motty/internal/studio/lsp/lsptest"
)

func TestLanguageServerChild(t *testing.T) { lsptest.RunIfChild() }

func testService(t *testing.T, mode string) (*Service, string, string) {
	t.Helper()
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "rpc.log")
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Start(context.Background(), Config{Command: command, Root: root, Args: []string{"-test.run=^TestLanguageServerChild$"},
		Env: []string{"STUDIO_LSP_TEST_LOG=" + log, "STUDIO_LSP_TEST_MODE=" + mode}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, root, log
}

func messages(t *testing.T, log string) []lsptest.Message {
	t.Helper()
	got, err := lsptest.Read(log)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func waitFor(t *testing.T, reason string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", reason)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func request(t *testing.T, s *Service, doc DocumentID, method string, params func(Encoding) any) json.RawMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	result, err := s.Call(ctx, doc, method, params)
	if err != nil {
		t.Fatal(err)
	}
	return result.Value
}

func methodNames(msgs []lsptest.Message) []string {
	methods := make([]string, len(msgs))
	for i, msg := range msgs {
		methods[i] = msg.Method
	}
	return methods
}

func TestDefinitionRootsDoNotGrantLanguageSync(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dependency, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "rpc.log")
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := Config{Command: command, Root: root, DefinitionRoots: []string{dependency},
		Args: []string{"-test.run=^TestLanguageServerChild$"}, Env: []string{"STUDIO_LSP_TEST_LOG=" + log}}
	s, err := Start(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	config.DefinitionRoots[0] = "."
	file := filepath.Join(dependency, "library.go")
	if !s.CanOpenDefinition(file) || s.ContainsPath(file) || s.CanOpenDefinition(file+".txt") || s.CanOpenDefinition(filepath.Join(dependency+"-other", "library.go")) {
		t.Fatal("unexpected source navigation scope")
	}
	s.Update(Document{DocumentID{file, 1, 0}, "go", "// private draft"})
	main := Document{DocumentID{filepath.Join(root, "main.go"), 2, 0}, "go", "package main\n"}
	s.Update(main)
	request(t, s, main.DocumentID, "test/ping", nil)
	s.Saved(Document{DocumentID{file, 3, 1}, "go", "// private draft"})
	s.Close()
	for _, msg := range messages(t, log) {
		if strings.Contains(string(msg.Params), "private draft") || strings.Contains(string(msg.Params), "library.go") {
			t.Fatal("a navigation-only source reached the language server")
		}
	}
	if invalid, err := Start(t.Context(), config); err == nil {
		invalid.Close()
		t.Fatal("accepted a relative definition root")
	}
}

func TestLargeBufferClosesAndRestoresLanguageOverlay(t *testing.T) {
	s, root, log := testService(t, "full")
	doc := Document{DocumentID{filepath.Join(root, "large.go"), 1, 0}, "go", "package main\n"}
	s.Update(doc)
	request(t, s, doc.DocumentID, "test/ping", nil)
	doc.Revision++
	doc.Text += strings.Repeat("x", 4<<20)
	s.Update(doc)
	waitFor(t, "close oversized overlay", func() bool { return slices.Contains(methodNames(messages(t, log)), "textDocument/didClose") })
	doc.Revision++
	doc.Text = "package main\n// back under limit\n"
	s.Update(doc)
	request(t, s, doc.DocumentID, "test/ping", nil)
	want := []string{"initialize", "initialized", "textDocument/didOpen", "test/ping", "textDocument/didClose", "textDocument/didOpen", "test/ping"}
	if got := methodNames(messages(t, log)); !slices.Equal(got, want) {
		t.Fatalf("unexpected language lifecycle: %v", got)
	}
}

func TestProcessLifecycleSavesAndReopensVersionedDocuments(t *testing.T) {
	s, root, log := testService(t, "incremental")
	if s.Status().Phase != "Idle" {
		t.Fatal("started before an open document")
	}
	doc := Document{DocumentID{filepath.Join(root, "中文 #.go"), 1, 0}, "go", "package main\n// 中文🙂\n"}
	s.Update(doc)
	if got := request(t, s, doc.DocumentID, "test/ping", func(enc Encoding) any { return enc }); string(got) != `"utf-8"` {
		t.Fatalf("negotiated encoding = %s", got)
	}
	updated := doc
	updated.Revision++
	updated.Text = strings.Replace(doc.Text, "🙂", "🙃新", 1)
	s.Saved(updated)
	latest := updated
	latest.Revision++
	latest.Text += "// unsaved\n"
	s.Update(latest)
	request(t, s, latest.DocumentID, "test/ping", nil)
	latest.Instance++ // reopening same URI must send close/open with a new wire version
	s.Update(latest)
	request(t, s, latest.DocumentID, "test/ping", nil)
	s.Close()
	got := messages(t, log)
	want := []string{"initialize", "initialized", "textDocument/didOpen", "test/ping", "textDocument/didChange", "textDocument/didSave", "textDocument/didChange", "test/ping", "textDocument/didClose", "textDocument/didOpen", "test/ping", "textDocument/didClose", "shutdown", "exit"}
	if !slices.Equal(methodNames(got), want) {
		t.Fatalf("wire order = %v", methodNames(got))
	}
	var change struct {
		Document versionedDocument `json:"textDocument"`
		Changes  []contentChange   `json:"contentChanges"`
	}
	if json.Unmarshal(got[4].Params, &change) != nil || change.Document.Version != 2 || len(change.Changes) != 1 || change.Changes[0].Range == nil {
		t.Fatalf("incremental change = %s", got[4].Params)
	}
	r := change.Changes[0]
	start, err := OffsetAt(doc.Text, r.Range.Start, UTF8)
	if err != nil {
		t.Fatal(err)
	}
	end, err := OffsetAt(doc.Text, r.Range.End, UTF8)
	if err != nil || doc.Text[:start]+r.Text+doc.Text[end:] != updated.Text {
		t.Fatalf("invalid incremental change = %+v", r)
	}
	var save struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(got[5].Params, &save) != nil || save.Text != updated.Text {
		t.Fatalf("save did not carry the matching saved revision: %s", got[5].Params)
	}
	var reopened documentParams[documentItem]
	if json.Unmarshal(got[9].Params, &reopened) != nil || reopened.Document.Version != 4 || reopened.Document.Text != latest.Text {
		t.Fatalf("reopened = %s", got[9].Params)
	}
}

func TestProcessCancelsStaleRequestAndRestartsWithUnsavedText(t *testing.T) {
	s, root, log := testService(t, "full")
	doc := Document{DocumentID{filepath.Join(root, "main.go"), 1, 0}, "go", "package main\n"}
	s.Update(doc)
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	pending := make(chan error, 1)
	go func() { _, err := s.Call(ctx, doc.DocumentID, "test/wait", nil); pending <- err }()
	waitFor(t, "in-flight request", func() bool { return slices.Contains(methodNames(messages(t, log)), "test/wait") })
	next := doc
	next.Revision++
	next.Text += "// 未保存🙂\n"
	s.Update(next)
	if err := <-pending; !errors.Is(err, ErrStale) {
		t.Fatalf("outdated call: %v", err)
	}
	if got := request(t, s, next.DocumentID, "test/ping", func(enc Encoding) any { return enc }); string(got) != `"utf-16"` {
		t.Fatalf("default encoding = %s", got)
	}
	waitFor(t, "sent cancellation", func() bool { return slices.Contains(methodNames(messages(t, log)), "$/cancelRequest") })
	_, err := s.Call(ctx, next.DocumentID, "test/crash", nil)
	if err == nil {
		t.Fatal("process crash unexpectedly returned a successful reply")
	}
	request(t, s, next.DocumentID, "test/ping", nil)
	if status := s.Status(); status.Phase != "Ready" || status.Restarts != 1 {
		t.Fatalf("not recovered: %+v", status)
	}
	var opened []documentItem
	for _, msg := range messages(t, log) {
		if msg.Method == "textDocument/didOpen" {
			var params documentParams[documentItem]
			if err := json.Unmarshal(msg.Params, &params); err != nil {
				t.Fatal(err)
			}
			opened = append(opened, params.Document)
		}
		if msg.Method == "textDocument/didChange" && (strings.Contains(string(msg.Params), `"range"`) || !strings.Contains(string(msg.Params), "未保存")) {
			t.Fatalf("full-sync server did not get full text: %s", msg.Params)
		}
	}
	if len(opened) != 2 || opened[1].Text != next.Text || opened[1].Version != 1 {
		t.Fatalf("fresh server did not receive latest unsaved text: %+v", opened)
	}
}

func TestDiagnosticsVersionAndRestartBudget(t *testing.T) {
	s, root, _ := testService(t, "incremental")
	doc := Document{DocumentID{filepath.Join(root, "main.go"), 1, 0}, "go", "package main\n"}
	s.Update(doc)
	uri, _ := FileURI(doc.Path)
	publish := func(version int, diagnostics string) {
		request(t, s, doc.DocumentID, "test/publish", func(Encoding) any {
			return map[string]any{"uri": uri, "version": version, "diagnostics": json.RawMessage(diagnostics)}
		})
	}
	publish(1, `[{}]`)
	if got, ok := s.Diagnostics(); !ok || got.Document != doc.DocumentID || string(got.Diagnostics) != `[{}]` {
		t.Fatalf("diagnostics = %+v", got)
	}
	doc.Revision++
	doc.Text += "// edit\n"
	s.Update(doc)
	publish(1, `[{}]`)
	if _, ok := s.Diagnostics(); ok {
		t.Fatal("old diagnostic version survived document change")
	}
	publish(2, `[]`)
	if got, ok := s.Diagnostics(); !ok || got.Document != doc.DocumentID || string(got.Diagnostics) != `[]` {
		t.Fatalf("empty current batch did not clear: %+v", got)
	}
	failed, root, log := testService(t, "crash-on-start")
	doc.Path = filepath.Join(root, "main.go")
	failed.Update(doc)
	waitFor(t, "restart budget", func() bool { return failed.Status().Phase == "Failed" })
	if got := methodNames(messages(t, log)); len(got) != 1+maxRestarts || failed.Status().Restarts != maxRestarts {
		t.Fatalf("unexpected restart count: %v, %+v", got, failed.Status())
	}
}

func TestProcessCloseReapsUnresponsiveServer(t *testing.T) {
	s, root, log := testService(t, "hang-on-shutdown")
	doc := Document{DocumentID{filepath.Join(root, "main.go"), 1, 0}, "go", "package main\n"}
	s.Update(doc)
	request(t, s, doc.DocumentID, "test/ping", nil)
	start := time.Now()
	s.Close() // Returns only after the process waiter has reaped the child.
	if time.Since(start) > stopTimeout+3*time.Second || s.Status().Phase != "Stopped" {
		t.Fatalf("shutdown fallback took %v: %+v", time.Since(start), s.Status())
	}
	methods := methodNames(messages(t, log))
	if !slices.Contains(methods, "shutdown") || slices.Contains(methods, "exit") {
		t.Fatalf("expected kill after shutdown timed out: %v", methods)
	}
}

func TestUntrustedPathDoesNotStartSession(t *testing.T) {
	s, root, log := testService(t, "incremental")
	doc := Document{DocumentID{filepath.Join(root, "..", "outside.go"), 1, 0}, "go", "package main\n"}
	s.Update(doc)
	if _, err := s.Call(context.Background(), doc.DocumentID, "test/ping", nil); !errors.Is(err, ErrStale) {
		t.Fatalf("document outside root did not get refused: %v", err)
	}
	s.Close()
	if got := messages(t, log); len(got) != 0 {
		t.Fatalf("out-of-root file started a service: %v", methodNames(got))
	}
}

func TestProcessFlushesSaveWhenClosing(t *testing.T) {
	s, root, log := testService(t, "incremental")
	doc := Document{DocumentID{filepath.Join(root, "main.go"), 1, 0}, "go", "package main\n"}
	s.Update(doc)
	request(t, s, doc.DocumentID, "test/ping", nil)
	doc.Revision++
	doc.Text += "// last save\n"
	s.Saved(doc)
	s.Close()
	got := methodNames(messages(t, log))
	want := []string{"textDocument/didChange", "textDocument/didSave", "textDocument/didClose", "shutdown", "exit"}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Fatalf("shutdown dropped a save barrier: %v", got)
	}
}
