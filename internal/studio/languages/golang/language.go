// Package golang adapts the Go language server's editor-facing LSP results.
package golang

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"motty/internal/studio/lsp"
)

// TestedVersion is the locally installed version used for Studio integration
// tests. Studio does not download or bundle the executable.
const TestedVersion = "v0.25.0"

var tagList = regexp.MustCompile(`^[\pL\p{Nd}_.]+(,[\pL\p{Nd}_.]+)*$`)

// BuildTags accepts only tag names, never arbitrary GOFLAGS or tool commands.
func BuildTags(tags string) (string, error) {
	if !tagList.MatchString(tags) {
		return "", errors.New("-go-tags must be a comma-separated list of Go build tags")
	}
	return "GOFLAGS=-tags=" + tags, nil
}

// Config opts in to gopls with no automatic dependency/toolchain downloads.
func Config(executable, workspace string) lsp.Config {
	return lsp.Config{Command: executable, Root: workspace, Env: []string{
		"GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOPACKAGESDRIVER=off", "GOVCS=*:off",
	}}
}

// At sends a position-based request against the exact synchronized buffer.
func At(ctx context.Context, service *lsp.Service, doc lsp.DocumentID, value string, offset int, method string) (lsp.Result, error) {
	uri, err := lsp.FileURI(doc.Path)
	if err != nil {
		return lsp.Result{}, err
	}
	// Negotiation only chooses the units, so validate the offset once before
	// asking the service to queue a request.
	if _, err := lsp.PositionAt(value, offset, lsp.UTF8); err != nil {
		return lsp.Result{}, err
	}
	return service.Call(ctx, doc, method, func(enc lsp.Encoding) any {
		position, _ := lsp.PositionAt(value, offset, enc)
		return struct {
			Document struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Position lsp.Position `json:"position"`
		}{struct {
			URI string `json:"uri"`
		}{uri}, position}
	})
}

type Span struct{ Start, End int }

type Edit struct {
	Span
	Text string
}

type Completion struct {
	Label, Detail string
	Edit          Edit
	Additional    []Edit
}

type wireEdit struct {
	Range   *lsp.Range `json:"range"`
	Replace *lsp.Range `json:"replace"` // InsertReplaceEdit: replace the whole token
	NewText string     `json:"newText"`
}

func spanAt(mapper lsp.LineMap, r *lsp.Range, enc lsp.Encoding) (Span, bool) {
	if r == nil {
		return Span{}, false
	}
	a, first := mapper.OffsetAt(r.Start, enc)
	b, last := mapper.OffsetAt(r.End, enc)
	return Span{a, b}, first == nil && last == nil && a <= b
}

func editAt(mapper lsp.LineMap, e wireEdit, enc lsp.Encoding) (Edit, bool) {
	r := e.Range
	if r == nil {
		r = e.Replace
	}
	span, ok := spanAt(mapper, r, enc)
	return Edit{span, e.NewText}, ok && !strings.ContainsRune(e.NewText, '\x00')
}

// Completions handles both CompletionList and CompletionItem[]. Snippets and
// commands are not advertised and never run. Additional same-file text edits
// accompany the main edit, or the candidate is omitted if any edit is invalid.
func Completions(result lsp.Result, value string, word Span) ([]Completion, error) {
	type item struct {
		Label      string     `json:"label"`
		Detail     string     `json:"detail"`
		InsertText string     `json:"insertText"`
		Format     int        `json:"insertTextFormat"`
		Edit       *wireEdit  `json:"textEdit"`
		Additional []wireEdit `json:"additionalTextEdits"`
		Command    *struct{}  `json:"command"`
	}
	var list struct {
		Items []item `json:"items"`
	}
	if len(result.Value) > 2<<20 {
		return nil, errors.New("completion response is too large")
	}
	if len(result.Value) > 0 && result.Value[0] == '[' {
		if err := json.Unmarshal(result.Value, &list.Items); err != nil {
			return nil, err
		}
	} else if err := json.Unmarshal(result.Value, &list); err != nil {
		return nil, err
	}
	if len(list.Items) == 0 {
		return nil, nil
	}
	mapper := lsp.NewLineMap(value)
	items := make([]Completion, 0, min(len(list.Items), 100))
	for _, entry := range list.Items {
		if len(items) == 100 {
			break
		}
		if entry.Label == "" || entry.Format == 2 || entry.Command != nil || len(entry.Additional) > 16 {
			continue
		}
		text := entry.InsertText
		if text == "" {
			text = entry.Label
		}
		out := Completion{Label: entry.Label, Detail: entry.Detail, Edit: Edit{word, text}}
		if entry.Edit != nil {
			var ok bool
			if out.Edit, ok = editAt(mapper, *entry.Edit, result.Encoding); !ok {
				continue
			}
		}
		for _, additional := range entry.Additional {
			e, ok := editAt(mapper, additional, result.Encoding)
			if !ok {
				break
			}
			out.Additional = append(out.Additional, e)
		}
		if len(out.Additional) == len(entry.Additional) {
			items = append(items, out)
		}
	}
	return items, nil
}

type Diagnostic struct {
	Span
	Message  string
	Source   string
	Severity int // LSP: 1 error, 2 warning, 3 info, 4 hint
}

func Diagnostics(publication lsp.Publication, value string) ([]Diagnostic, error) {
	if len(publication.Diagnostics) > 1<<20 {
		return nil, errors.New("diagnostic response is too large")
	}
	var incoming []struct {
		Range    *lsp.Range `json:"range"`
		Message  string     `json:"message"`
		Source   string     `json:"source"`
		Severity int        `json:"severity"`
	}
	if err := json.Unmarshal(publication.Diagnostics, &incoming); err != nil || len(incoming) == 0 {
		return nil, err
	}
	mapper := lsp.NewLineMap(value)
	batch := make([]Diagnostic, 0, min(len(incoming), 256))
	for _, item := range incoming {
		if len(batch) == 256 {
			break
		}
		span, ok := spanAt(mapper, item.Range, publication.Encoding)
		if ok && item.Message != "" {
			batch = append(batch, Diagnostic{span, item.Message, item.Source, item.Severity})
		}
	}
	return batch, nil
}

type Location struct {
	Path     string
	Position lsp.Position
}

// Definitions accepts Location, Location[] or LocationLink[]. The caller may
// elect to open only targets within the selected workspace.
func Definitions(value json.RawMessage) ([]Location, error) {
	type link struct {
		URI       string     `json:"uri"`
		Range     *lsp.Range `json:"range"`
		Target    string     `json:"targetUri"`
		Selection *lsp.Range `json:"targetSelectionRange"`
	}
	if len(value) > 1<<20 {
		return nil, errors.New("definition response is too large")
	}
	var links []link
	if len(value) > 0 && value[0] == '[' {
		if err := json.Unmarshal(value, &links); err != nil {
			return nil, err
		}
	} else {
		var one link
		if err := json.Unmarshal(value, &one); err != nil {
			return nil, err
		}
		links = []link{one}
	}
	var targets []Location
	for _, target := range links[:min(32, len(links))] {
		uri, r := target.URI, target.Range
		if target.Target != "" {
			uri, r = target.Target, target.Selection
		}
		path, err := lsp.FilePath(uri)
		if err == nil && r != nil && strings.EqualFold(filepath.Ext(path), ".go") {
			targets = append(targets, Location{path, r.Start})
		}
	}
	return targets, nil
}
