package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
)

type syncKind int

const (
	syncNone syncKind = iota
	syncFull
	syncIncremental
)

type capabilities struct {
	Encoding  Encoding
	OpenClose bool
	Change    syncKind
	Save      bool
	SaveText  bool
}

func initialize(ctx context.Context, c *client, root, name string) (capabilities, error) {
	result, err := c.call(ctx, "initialize", map[string]any{
		"processId": os.Getpid(), "clientInfo": map[string]string{"name": "Motty Studio"},
		"rootUri": root, "workspaceFolders": []map[string]string{{"uri": root, "name": name}},
		"capabilities": map[string]any{
			"general": map[string]any{"positionEncodings": []Encoding{UTF16, UTF8}},
			"textDocument": map[string]any{
				"synchronization":    map[string]bool{"didSave": true},
				"publishDiagnostics": map[string]bool{"versionSupport": true},
				"completion":         map[string]any{"completionItem": map[string]bool{"snippetSupport": false, "insertReplaceSupport": true}},
			},
		},
	})
	if err != nil {
		return capabilities{}, err
	}
	caps, err := decodeCapabilities(result)
	if err != nil {
		return caps, err
	}
	return caps, c.notify(ctx, "initialized", struct{}{})
}

func decodeCapabilities(result []byte) (capabilities, error) {
	var response struct {
		Capabilities *struct {
			Encoding Encoding        `json:"positionEncoding"`
			Sync     json.RawMessage `json:"textDocumentSync"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(result, &response); err != nil || response.Capabilities == nil {
		return capabilities{}, errors.New("invalid LSP initialize result")
	}
	caps := capabilities{Encoding: response.Capabilities.Encoding}
	switch caps.Encoding {
	case "":
		caps.Encoding = UTF16
	case UTF8, UTF16:
	default:
		return caps, errors.New("unsupported LSP position encoding")
	}
	raw := response.Capabilities.Sync
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return caps, nil
	}
	if raw[0] == '{' {
		var options struct {
			OpenClose bool            `json:"openClose"`
			Change    syncKind        `json:"change"`
			Save      json.RawMessage `json:"save"`
		}
		if err := json.Unmarshal(raw, &options); err != nil {
			return caps, err
		}
		caps.OpenClose, caps.Change = options.OpenClose, options.Change
		if len(options.Save) > 0 && options.Save[0] == '{' {
			var save struct {
				IncludeText bool `json:"includeText"`
			}
			if err := json.Unmarshal(options.Save, &save); err != nil {
				return caps, err
			}
			caps.Save, caps.SaveText = true, save.IncludeText
		} else if len(options.Save) > 0 {
			if err := json.Unmarshal(options.Save, &caps.Save); err != nil {
				return caps, err
			}
		}
	} else {
		if err := json.Unmarshal(raw, &caps.Change); err != nil {
			return caps, err
		}
		caps.OpenClose = caps.Change != syncNone // legacy numeric registration
	}
	if caps.Change < syncNone || caps.Change > syncIncremental {
		return caps, errors.New("invalid LSP document synchronization mode")
	}
	return caps, nil
}

type textDocument struct {
	URI string `json:"uri"`
}

type versionedDocument struct {
	textDocument
	Version int `json:"version"`
}

type documentItem struct {
	versionedDocument
	Language string `json:"languageId"`
	Text     string `json:"text"`
}

type documentParams[T any] struct {
	Document T `json:"textDocument"`
}
