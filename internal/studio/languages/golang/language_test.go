package golang

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"motty/internal/studio/lsp"
)

func TestBuildTagsRejectOtherFlags(t *testing.T) {
	if got, err := BuildTags("dev,vivahead"); err != nil || got != "GOFLAGS=-tags=dev,vivahead" {
		t.Fatalf("build tags = %q (%v)", got, err)
	}
	for _, tags := range []string{"", "dev,", "dev,,headless", "dev -x", "dev\n-mod=mod", "-tags=x"} {
		if _, err := BuildTags(tags); err == nil {
			t.Errorf("accepted %q", tags)
		}
	}
}

func TestCompletionsTranslateUTF16TextEditsAndSkipUnsupportedActions(t *testing.T) {
	const value = "package p\nvar _ = \"中🙂\"; pr\n"
	result := lsp.Result{Encoding: lsp.UTF16, Value: json.RawMessage(`{"items":[
		{"label":"print","textEdit":{"newText":"print","replace":{"start":{"line":1,"character":15},"end":{"line":1,"character":17}}},"additionalTextEdits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}},"newText":"import \"fmt\"\n"}]},
		{"label":"snippet","insertTextFormat":2},
		{"label":"command","command":{"command":"execute"}},
		{"label":"bad","textEdit":{"newText":"x","range":{"start":{"line":1,"character":11},"end":{"line":1,"character":17}}}}
	]}`)}
	items, err := Completions(result, value, Span{})
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	item := items[0]
	if item.Label != "print" || value[item.Edit.Start:item.Edit.End] != "pr" || len(item.Additional) != 1 || item.Additional[0].Start != len("package p\n") {
		t.Fatalf("converted completion = %+v", item)
	}
}

func TestDiagnosticsAndDefinitionLocations(t *testing.T) {
	pub := lsp.Publication{Encoding: lsp.UTF16, Diagnostics: json.RawMessage(`[
		{"range":{"start":{"line":0,"character":1},"end":{"line":0,"character":3}},"message":"emoji","source":"compiler","severity":2},
		{"range":{"start":{"line":0,"character":2},"end":{"line":0,"character":3}},"message":"split surrogate"}
	]`)}
	batch, err := Diagnostics(pub, "中🙂\n")
	if err != nil || len(batch) != 1 || batch[0] != (Diagnostic{Span{3, 7}, "emoji", "compiler", 2}) {
		t.Fatalf("diagnostics = %+v (%v)", batch, err)
	}
	path := filepath.Join(t.TempDir(), "中文 #.go")
	uri, err := lsp.FileURI(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal([]any{map[string]any{"uri": "https://example.invalid/f.go", "range": lsp.Range{}},
		map[string]any{"targetUri": uri, "targetSelectionRange": lsp.Range{Start: lsp.Position{Line: 7, Character: 2}}}})
	if err != nil {
		t.Fatal(err)
	}
	targets, err := Definitions(raw)
	if err != nil || len(targets) != 1 || targets[0].Path != path || targets[0].Position.Line != 7 {
		t.Fatalf("definition = %+v (%v)", targets, err)
	}
}
