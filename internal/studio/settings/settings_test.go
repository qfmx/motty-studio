package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLayersAndConflict(t *testing.T) {
	root := t.TempDir()
	user := Config{}.With("", Values{"theme": "Dark", "fontSize": "18"})
	both := user.With(root, Values{"fontSize": "12", "save": "Ctrl+M"})
	if err := both.Validate(); err != nil {
		t.Fatal(err)
	}
	if v := both.Effective(root); v["fontSize"] != "12" || v["theme"] != "Dark" || v["save"] != "Ctrl+M" {
		t.Fatal(v)
	}
	if both.Effective("")["save"] != "Ctrl+S" || both.With(root, nil).Effective(root)["fontSize"] != "18" || both.Effective(root)["fontSize"] != "12" {
		t.Fatal("mutated another layer")
	}
	conflict := both.With("", Values{"new": "Ctrl+M"})
	if err := conflict.Validate(); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatal("missed conflict between user and project bindings", err)
	}
	for _, raw := range []string{"Ctrl+A", "Ctrl+Z", "Ctrl+Shift+Z", "F7", "Ctrl+F8", "A", "Ctrl+Ctrl+S", "Ctrl+N+O"} {
		if _, err := Normalize(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	if got, err := Normalize(" shift + Ctrl + alt + t "); err != nil || got != "Ctrl+Alt+Shift+T" {
		t.Fatal(got, err)
	}
}
func TestBoundedRecentAndPinned(t *testing.T) {
	root := t.TempDir()
	name := func(i int) string { return filepath.Join(root, fmt.Sprint(i)) }
	h := History{}.Visit(name(0)).Pin(name(0), true)
	for i := 1; i <= 25; i++ {
		h = h.Visit(name(i))
	}
	if err := h.Validate(); err != nil || len(h.Projects) != 21 || h.Projects[0].Path != name(25) || h.Projects[20] != (Project{name(0), true}) {
		t.Fatal(h, err)
	}
	next := h.Visit(name(6)).Visit(name(6))
	if len(next.Projects) != 21 || next.Projects[0].Path != name(6) || h.Projects[0].Path != name(25) {
		t.Fatal("visit did not deduplicate or changed older snapshot")
	}
	merged := next.Relocate(name(0), name(6))
	if len(merged.Projects) != 20 || !slices.Equal(merged.ClearRecent().Projects, []Project{{name(6), true}}) {
		t.Fatal("relocation duplicated or lost pin", merged)
	}
	if len(merged.Pin(name(6), false).ClearRecent().Projects) != 0 || len(merged.Remove(name(6)).Projects) != 19 {
		t.Fatal("cannot unpin or remove")
	}
}
func TestFilePreservesInvalidOrChangedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	for _, bad := range []string{"", "{", `{"version":99}`, `{"version":1,"user":{"theme":"unknown"}}`, `{"version":1,"user":{"new":"Ctrl+S"}}`, `{"version":1,"extra":1}`, `{"version":1} []`} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		file, cfg := Open(path, Config{Version: Version}, nil)
		if file.Err() == nil || cfg.Effective("")["theme"] != "Studio" {
			t.Fatal("invalid settings not handled", bad)
		}
		file.Save(cfg)
		file.Close()
		if data, err := os.ReadFile(path); err != nil || string(data) != bad {
			t.Fatal("overwrote invalid settings", err)
		}
	}
	write := func(data string) {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"version":1}`)
	file, cfg := Open(path, Config{Version: Version}, nil)
	write("external")
	file.Save(cfg.With("", Values{"theme": "Dark"}))
	file.Close()
	if data, err := os.ReadFile(path); err != nil || string(data) != "external" || file.Err() == nil {
		t.Fatal("overwrote concurrent changes", err)
	}
}
func TestFileDrainsLatestOnClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recent.json")
	file, h := Open(path, History{Version: Version}, nil)
	for i := 0; i < 100; i++ {
		h = h.Visit(filepath.Join(filepath.Dir(path), fmt.Sprint(i)))
		file.Save(h)
	}
	file.Close()
	if err := file.Err(); err != nil {
		t.Fatal(err)
	}
	loaded, got := Open(path, History{Version: Version}, nil)
	defer loaded.Close()
	if err := loaded.Err(); err != nil || !slices.Equal(got.Projects, h.Projects) {
		t.Fatal(err, got)
	}
}

func TestST019ExistingReopenChord(t *testing.T) {
	root := t.TempDir()
	cfg := Config{}.With(root, Values{"saveAll": "Ctrl+Shift+T"})
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Effective(root)["reopenTab"] != "" || cfg.Effective("")["reopenTab"] != "Ctrl+Shift+T" {
		t.Fatal("default displaced existing project shortcut")
	}
	if err := cfg.With("", Values{"reopenTab": "Ctrl+Shift+T"}).Validate(); err == nil {
		t.Fatal("accepted explicit conflict")
	}
}
