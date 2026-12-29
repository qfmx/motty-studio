package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestST020QueueBarriers(t *testing.T) {
	a := Document{DocumentID{"a.go", 1, 1}, "go", "a1"}
	b := Document{DocumentID{"b.go", 2, 1}, "go", "b1"}
	var s Service
	s.enqueue(syncEvent{doc: a})
	s.enqueue(syncEvent{doc: b})
	a.Revision++
	a.Text = "a2"
	s.enqueue(syncEvent{doc: a})
	s.enqueue(syncEvent{doc: a, save: true})
	a.Revision++
	a.Text = "a3"
	s.enqueue(syncEvent{doc: a})
	s.enqueue(syncEvent{doc: a, close: true})
	a.Instance++
	a.Text = "reopen"
	s.enqueue(syncEvent{doc: a})
	var got []string
	for _, e := range s.pending {
		switch {
		case e.close:
			got = append(got, "close")
		case e.save:
			got = append(got, "save "+e.doc.Text)
		default:
			got = append(got, e.doc.Text)
		}
	}
	if !slices.Equal(got, []string{"a2", "b1", "save a2", "a3", "close", "reopen"}) {
		t.Fatal(got)
	}
}

func TestST020InterleavedOverlays(t *testing.T) {
	s, root, log := testService(t, "incremental")
	a := Document{DocumentID{filepath.Join(root, "a.go"), 1, 0}, "go", "package a\n"}
	b := Document{DocumentID{filepath.Join(root, "b.go"), 2, 0}, "go", "package b\n"}
	ping := func(d Document) { request(t, s, d.DocumentID, "test/ping", nil) }
	s.Update(a)
	ping(a)
	s.Update(b)
	ping(b)
	s.Focus(a.Instance)
	s.Update(a)
	s.Focus(b.Instance)
	s.Update(b)
	a.Revision++
	a.Text += "// 中文🙂\n"
	s.Update(a)
	ping(b)
	msgs := messages(t, log)
	if !slices.Equal(methodNames(msgs), []string{"initialize", "initialized", "textDocument/didOpen", "test/ping", "textDocument/didOpen", "test/ping", "textDocument/didChange", "test/ping"}) {
		t.Fatal(methodNames(msgs))
	}
	var change struct {
		ID      versionedDocument `json:"textDocument"`
		Changes []contentChange   `json:"contentChanges"`
	}
	uri, _ := FileURI(a.Path)
	if err := json.Unmarshal(msgs[6].Params, &change); err != nil || change.ID.URI != uri || len(change.Changes) != 1 || change.Changes[0].Text != "// 中文🙂\n" {
		t.Fatalf("wrong incremental baseline: %s", msgs[6].Params)
	}
	publish := func(d Document, v int, body string) {
		u, _ := FileURI(d.Path)
		request(t, s, b.DocumentID, "test/publish", func(Encoding) any {
			return map[string]any{"uri": u, "version": v, "diagnostics": json.RawMessage(body)}
		})
	}
	publish(a, 3, `[{"message":"A"}]`)
	publish(b, 2, `[{"message":"B"}]`)
	publish(a, 1, `[]`)
	pa, ok := s.DiagnosticsFor(a.DocumentID, 0)
	if !ok || string(pa.Diagnostics) != `[{"message":"A"}]` {
		t.Fatal(pa)
	}
	pb, ok := s.DiagnosticsFor(b.DocumentID, 0)
	if !ok || string(pb.Diagnostics) != `[{"message":"B"}]` {
		t.Fatal(pb)
	}
	publish(b, 2, `[]`)
	if !s.IsLatest(pa) || s.IsLatest(pb) {
		t.Fatal("one URI invalidated another's diagnostics")
	}
	old := a
	s.CloseDocument(a.DocumentID)
	a.Instance = 3
	s.Update(a)
	ping(a)
	s.CloseDocument(old.DocumentID)
	s.Saved(old)
	publish(old, 3, `[{"message":"late"}]`)
	if _, ok := s.DiagnosticsFor(a.DocumentID, 0); ok || s.IsLatest(pa) {
		t.Fatal("old instance diagnostics survived reopen")
	}
	publish(a, 4, `[]`)
	if _, ok := s.DiagnosticsFor(a.DocumentID, 0); !ok {
		t.Fatal("new instance did not accept its own version")
	}
	ping(b)
	s.Close()
	methods := methodNames(messages(t, log))
	opens, closes := 0, 0
	for _, m := range methods {
		if m == "textDocument/didOpen" {
			opens++
		}
		if m == "textDocument/didClose" {
			closes++
		}
	}
	if opens != 3 || closes != 3 || slices.Contains(methods, "textDocument/didSave") {
		t.Fatal(methods)
	}
}

func TestST020OtherDocumentDoesNotCancelRequest(t *testing.T) {
	s, root, log := testService(t, "full")
	a := Document{DocumentID{filepath.Join(root, "a.go"), 1, 0}, "go", "package a"}
	b := Document{DocumentID{filepath.Join(root, "b.go"), 2, 0}, "go", "package b"}
	s.Update(a)
	s.Update(b)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	pending := make(chan error, 1)
	go func() { _, err := s.Call(ctx, a.DocumentID, "test/wait", nil); pending <- err }()
	waitFor(t, "A request", func() bool { return slices.Contains(methodNames(messages(t, log)), "test/wait") })
	b.Revision++
	b.Text += "\n"
	s.Update(b)
	request(t, s, b.DocumentID, "test/releaseCompletion", func(Encoding) any { return "delivered" })
	if err := <-pending; err != nil {
		t.Fatal("editing B canceled A", err)
	}
}

func TestST020HundredDocumentsRestart(t *testing.T) {
	s, root, log := testService(t, "full")
	docs := make([]Document, 100)
	for i := range docs {
		docs[i] = Document{DocumentID{filepath.Join(root, fmt.Sprintf("f%d.go", i)), uint64(i + 1), 0}, "go", "package main\n"}
		s.Update(docs[i])
		if i == 0 {
			request(t, s, docs[0].DocumentID, "test/ping", nil)
		}
	}
	for _, i := range []int{8, 55, 99} {
		docs[i].Revision++
		docs[i].Text += fmt.Sprintf("var draft%d = 1\n", i)
		s.Update(docs[i])
	}
	s.Focus(docs[87].Instance)
	request(t, s, docs[87].DocumentID, "test/ping", nil)
	if status := s.Status(); status.Documents != 100 || status.Restarts != 0 {
		t.Fatal(status)
	}
	before := messages(t, log)
	count := 0
	for _, m := range before {
		if m.Method == "initialize" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("expected one process", count)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if _, err := s.Call(ctx, docs[87].DocumentID, "test/crash", nil); err == nil {
		t.Fatal("crash succeeded")
	}
	request(t, s, docs[87].DocumentID, "test/ping", nil)
	if status := s.Status(); status.Restarts != 1 || status.Documents != 100 {
		t.Fatal(status)
	}
	var replay []documentItem
	for _, m := range messages(t, log)[len(before):] {
		if m.Method == "textDocument/didOpen" {
			var p documentParams[documentItem]
			if err := json.Unmarshal(m.Params, &p); err != nil {
				t.Fatal(err)
			}
			replay = append(replay, p.Document)
		}
	}
	if len(replay) != 100 {
		t.Fatalf("replayed %d documents", len(replay))
	}
	seen := make(map[string]string)
	for _, item := range replay {
		seen[item.URI] = item.Text
	}
	for _, d := range docs {
		uri, _ := FileURI(d.Path)
		if seen[uri] != d.Text {
			t.Fatal("lost overlay", uri)
		}
	}
	for i, index := range []int{87, 8, 55, 99} {
		uri, _ := FileURI(docs[index].Path)
		if replay[i].URI != uri {
			t.Fatal("restart priority", i, replay[i].URI)
		}
	}
}
