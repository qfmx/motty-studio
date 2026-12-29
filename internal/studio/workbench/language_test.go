package workbench

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/lsp"
	"motty/internal/studio/lsp/lsptest"
)

func TestWorkbenchLanguageChild(t *testing.T) { lsptest.RunIfChild() }

func TestST014EditAfterServerFailure(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "文档.go")
	log := filepath.Join(root, "rpc.log")
	writeFile(t, path, "package main\r\n")
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, d := openWorkbench(t, DefaultLayout())
	s, err := lsp.Start(t.Context(), lsp.Config{Command: command, Root: root, Wake: w.files.wake,
		Args: []string{"-test.run=^TestWorkbenchLanguageChild$"}, Env: []string{"STUDIO_LSP_TEST_LOG=" + log, "STUDIO_LSP_TEST_MODE=crash-on-start"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	w.AttachLanguage(s)
	if _, err := os.Stat(log); !os.IsNotExist(err) || s.Status().Phase != "Idle" {
		t.Fatal("scratch unexpectedly launched a tool")
	}
	w.OpenPath(path)
	waitFile(t, w, d)
	const comment = "// 中文🙂e\u0301"
	if err := d.Type(comment); err != nil {
		t.Fatal(err)
	}
	waitLanguage(t, d, "server restart limit", func() bool { return s.Status().Phase == "Failed" }, s)
	if !w.doc.Dirty() || w.doc.Text() != comment+"package main\n" {
		t.Fatal("server failures replaced the draft")
	}
	if err := d.Type("\n"); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 'z')
	if err := d.Type("\n"); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, 's')
	waitFile(t, w, d)
	expectFile(t, path, comment+"\r\npackage main\r\n")
}

func TestLanguageFollowsOpenCommittedEditsSaveAndNew(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "rpc.log")
	workspace := filepath.Join(root, "中文 source.go")
	writeFile(t, workspace, "package main\r\n// 原文🙂\r\n")
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, d := openWorkbench(t, DefaultLayout())
	service, err := lsp.Start(context.Background(), lsp.Config{Command: command, Root: root, Wake: w.files.wake,
		Args: []string{"-test.run=^TestWorkbenchLanguageChild$"}, Env: []string{"STUDIO_LSP_TEST_LOG=" + log}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	w.AttachLanguage(service)
	if service.Status().Phase != "Idle" {
		t.Fatal("scratch buffer started a language server")
	}
	pickOpen(t, d, workspace)
	waitFile(t, w, d)
	call := func() {
		t.Helper()
		source, ok := w.doc.SourceSnapshot()
		if !ok {
			t.Fatal("unexpected active composition")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		id := lsp.DocumentID{Path: w.doc.Path(), Instance: uint64(w.docID) + 1, Revision: source.Revision()}
		if _, err := service.Call(ctx, id, "test/ping", nil); err != nil {
			t.Fatal(err)
		}
	}
	call()
	if err := d.Compose("zhongwen"); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("// 未保存的中文🙂\n"); err != nil {
		t.Fatal(err)
	}
	call()
	shortcut(t, d, 'z')
	call()
	if handled, err := d.ShortcutChord(ui.Primary|ui.Shift, 'z'); err != nil || !handled {
		t.Fatalf("redo = %t, %v", handled, err)
	}
	call()
	shortcut(t, d, 's')
	waitFile(t, w, d)
	call()
	original := w.openDocument
	shortcut(t, d, 'n')
	// An untitled tab changes only focus. Keep the original callable until
	// the last tab for its URI actually closes.
	if _, err := service.Call(t.Context(), original.analysis.id, "test/ping", nil); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Close tab 中文 source.go")
	deadline := time.Now().Add(5 * time.Second)
	for {
		written, err := lsptest.Read(log)
		if err != nil {
			t.Fatal(err)
		}
		var lifecycle []string
		last := ""
		for _, msg := range written {
			if !strings.HasPrefix(msg.Method, "textDocument/") {
				continue
			}
			lifecycle = append(lifecycle, msg.Method)
			if strings.Contains(string(msg.Params), "zhongwen") {
				t.Fatal("IME preedit was sent to the language server")
			}
			if msg.Method == "textDocument/didSave" {
				var params struct {
					Text string `json:"text"`
				}
				if err := json.Unmarshal(msg.Params, &params); err != nil {
					t.Fatal(err)
				}
				last = params.Text
			}
		}
		if slices.Contains(lifecycle, "textDocument/didClose") {
			want := []string{"textDocument/didOpen", "textDocument/didChange", "textDocument/didChange", "textDocument/didChange", "textDocument/didSave", "textDocument/didClose"}
			if !slices.Equal(lifecycle, want) || last != "// 未保存的中文🙂\npackage main\n// 原文🙂\n" {
				t.Fatalf("lifecycle = %v, saved = %q", lifecycle, last)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("closing a background tab did not close its overlay: %v", lifecycle)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSupersededCompletionDoesNotReopenAfterFocusChange(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "rpc.log")
	source := filepath.Join(root, "main.go")
	writeFile(t, source, "package main\nvar result = pr\n")
	command, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, d := openWorkbench(t, DefaultLayout())
	s, err := lsp.Start(context.Background(), lsp.Config{Command: command, Root: root, Wake: w.files.wake,
		Args: []string{"-test.run=^TestWorkbenchLanguageChild$"}, Env: []string{"STUDIO_LSP_TEST_LOG=" + log, "STUDIO_LSP_TEST_MODE=editor"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	w.AttachLanguage(s)
	w.OpenPath(source)
	waitFile(t, w, d)
	waitMessages := func(method string, count int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			msgs, err := lsptest.Read(log)
			if err != nil {
				t.Fatal(err)
			}
			seen := 0
			for _, msg := range msgs {
				if msg.Method == method {
					seen++
				}
			}
			if seen >= count {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("did not receive %s: %v", method, msgs)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	trigger := func() {
		t.Helper()
		if err := d.Key(gfx.KeySpace, gfx.ModifierControl); err != nil {
			t.Fatal(err)
		}
	}
	caret := len(w.doc.Text()) - 1
	if err := d.SelectText(caret, caret); err != nil {
		t.Fatal(err)
	}
	trigger()
	waitMessages("textDocument/completion", 1)
	shortcut(t, d, '1')
	waitMessages("$/cancelRequest", 1)
	snapshot, _ := w.doc.SourceSnapshot()
	release := func(label string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := s.Call(ctx, w.documentID(snapshot), "test/releaseCompletion", func(lsp.Encoding) any {
			return []map[string]string{{"label": label}}
		}); err != nil {
			t.Fatal(err)
		}
	}
	release("staleCandidate")
	shortcut(t, d, '2')
	if completionVisible(d) {
		t.Fatal("late response reopened a dismissed completion")
	}
	trigger()
	waitMessages("textDocument/completion", 2)
	release("freshCandidate")
	waitLanguage(t, d, "latest completion", func() bool { _, ok := hit(d, "freshCandidate"); return ok }, s)
	click(t, d, "freshCandidate")
	if !strings.Contains(w.doc.Text(), "= freshCandidate") {
		t.Fatalf("fresh candidate not applied: %q", w.doc.Text())
	}
}
