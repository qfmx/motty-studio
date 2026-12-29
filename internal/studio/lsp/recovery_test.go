package lsp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestST014GoplsRecovery(t *testing.T) {
	command := os.Getenv("STUDIO_TEST_GOPLS")
	if command == "" {
		t.Skip("set STUDIO_TEST_GOPLS to the pinned executable")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "main.go")
	const disk = "package main\nfunc main() {}\n"
	if err := os.WriteFile(path, []byte(disk), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.invalid/recovery\n\ngo 1.26.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Start(t.Context(), Config{Command: command, Root: root, Env: []string{
		"GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOWORK=off", "GOENV=off", "GOPACKAGESDRIVER=off", "GOVCS=*:off",
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	doc := Document{DocumentID{path, 1, 0}, "go", disk}
	siblingPath := filepath.Join(root, "sibling.go")
	const siblingDisk = "package main\n"
	if err := os.WriteFile(siblingPath, []byte(siblingDisk), 0600); err != nil {
		t.Fatal(err)
	}
	sibling := Document{DocumentID{siblingPath, 2, 1}, "go", siblingDisk + "var otherDraft = 6\n"}
	symbols := func(doc Document) Result {
		t.Helper()
		uri, err := FileURI(doc.Path)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		result, err := s.Call(ctx, doc.DocumentID, "textDocument/documentSymbol", func(Encoding) any {
			return map[string]any{"textDocument": map[string]string{"uri": uri}}
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	s.Update(doc)
	initial := symbols(doc)
	s.Update(sibling)
	doc.Revision++
	doc.Text += "// 中文🙂e\u0301\nvar onlyInMemory = 5\n"
	s.Update(doc)
	if !strings.Contains(string(symbols(doc).Value), "onlyInMemory") {
		t.Fatal("gopls did not see the draft before the interruption")
	}
	// Close only this service's owned process, never another running gopls.
	s.mu.Lock()
	owned := s.client.stream
	s.mu.Unlock()
	if err := owned.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "new gopls generation", func() bool { return s.Status().Restarts == 1 })
	recovered := symbols(doc)
	other := symbols(sibling)
	if other.Generation != recovered.Generation || !strings.Contains(string(other.Value), "otherDraft") {
		t.Fatal("sibling overlay lost after restart")
	}
	if data, err := os.ReadFile(siblingPath); err != nil || string(data) != siblingDisk {
		t.Fatal("recovery wrote to sibling file", err)
	}
	if recovered.Generation == initial.Generation || !strings.Contains(string(recovered.Value), "onlyInMemory") || s.HasConnection(initial.Generation) {
		t.Fatalf("unsaved overlay not restored by new process: %v", s.Status())
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != disk {
		t.Fatalf("recovery wrote to the source file: %v", err)
	}
}
