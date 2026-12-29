// Package settings owns Studio's local, non-executable preferences and history.
package settings

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const Version = 1

type Option struct {
	ID, Label string
	Choices   []string
	Default   string
}

var GoTools = []string{"go", "gopls", "dlv"}

var Options = []Option{
	{"snapshots", "Draft snapshots", []string{"On", "Off"}, "On"},
	{"theme", "Theme", []string{"Studio", "System", "Light", "Dark"}, "Studio"},
	{"fontSize", "Font size", sizes(10, 26), "14"},
	{"tabWidth", "Tab width", sizes(1, 8), "4"},
	{"indentGuides", "Indent guides", []string{"On", "Off"}, "On"},
	{"currentLine", "Highlight current line", []string{"On", "Off"}, "On"},
}

func sizes(min, max int) []string {
	var out []string
	for n := min; n <= max; n++ {
		out = append(out, strconv.Itoa(n))
	}
	return out
}

type Command struct{ ID, Label, Default string }

// Bindings use Ctrl as the portable primary modifier (Cmd on macOS).
var Commands = []Command{
	{"terminal", "Terminal", ""},
	{"find", "Find", "Ctrl+F"},
	{"replace", "Replace", "Ctrl+R"},
	{"search", "Project Search", "Ctrl+Shift+F"},
	{"quick", "Quick Open", "Ctrl+Shift+N"},
	{"split", "Open in Other Group", ""},
	{"moveView", "Move to Other Group", ""},
	{"merge", "Merge Groups", ""},
	{"settings", "Settings", "Ctrl+Alt+S"},
	{"commands", "Search Commands", "Ctrl+Shift+A"},
	{"recent", "Recent Projects", "Ctrl+Alt+O"},
	{"openFolder", "Open Folder", ""},
	{"closeProject", "Close Project", ""},
	{"new", "New File", "Ctrl+N"},
	{"open", "Open File", "Ctrl+O"},
	{"save", "Save File", "Ctrl+S"},
	{"saveAs", "Save File As", "Ctrl+Shift+S"},
	{"saveAll", "Save All", ""},
	{"closeFile", "Close File", "Ctrl+W"},
	{"closeAll", "Close All", ""},
	{"keepTab", "Keep Open", ""},
	{"closeOthers", "Close Other Tabs", ""},
	{"reopenTab", "Reopen Closed Tab", "Ctrl+Shift+T"},
	{"tabBack", "Go Back in Tab History", ""},
	{"tabForward", "Go Forward in Tab History", ""},
	{"toggleProject", "Toggle Project", "Ctrl+B"},
	{"toggleTools", "Toggle Tools", "Ctrl+J"},
	{"focusProject", "Focus Project", "Ctrl+1"},
	{"focusEditor", "Focus Editor", "Ctrl+2"},
	{"focusTools", "Focus Tools", "Ctrl+3"},
}

// Missing entries inherit; an empty shortcut explicitly unbinds it. Maps are
// immutable once published to the workbench and the persistence worker.
type Values map[string]string
type Config struct {
	Version  int               `json:"version"`
	User     Values            `json:"user,omitempty"`
	Projects map[string]Values `json:"projects,omitempty"`
}

func (c Config) Effective(root string) Values {
	out := Values{"searchExclude": ""}
	for _, id := range GoTools {
		out[id] = ""
	}
	for _, o := range Options {
		out[o.ID] = o.Default
	}
	for _, cmd := range Commands {
		out[cmd.ID] = cmd.Default
	}
	maps.Copy(out, c.User)
	if root != "" {
		maps.Copy(out, c.Projects[root])
	}
	// Preserve pre-existing custom bindings when introducing new defaults.
	for _, id := range []string{"reopenTab", "find", "replace", "search", "quick"} {
		_, user := c.User[id]
		_, project := c.Projects[root][id]
		if user || project {
			continue
		}
		for _, cmd := range Commands {
			if cmd.ID != id && out[cmd.ID] == out[id] {
				out[id] = ""
				break
			}
		}
	}
	return out
}

func (c Config) With(root string, layer Values) Config {
	c.Version = Version
	if root == "" {
		c.User = maps.Clone(layer)
		return c
	}
	c.Projects = maps.Clone(c.Projects)
	if len(layer) == 0 {
		delete(c.Projects, root)
		return c
	}
	if c.Projects == nil {
		c.Projects = map[string]Values{}
	}
	c.Projects[root] = maps.Clone(layer)
	return c
}

// Normalize accepts one primary chord. Editor and debugger shortcuts are
// reserved; they must not disappear behind a page-wide shortcut.
func Normalize(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	parts := strings.Split(strings.ToUpper(value), "+")
	key := strings.TrimSpace(parts[len(parts)-1])
	var ctrl, shift, alt bool
	invalid := fmt.Errorf("use Ctrl, optional Alt / Shift and one letter or digit")
	for _, part := range parts[:len(parts)-1] {
		switch strings.TrimSpace(part) {
		case "CTRL", "CMD":
			if ctrl {
				return "", invalid
			}
			ctrl = true
		case "SHIFT":
			if shift {
				return "", invalid
			}
			shift = true
		case "ALT":
			if alt {
				return "", invalid
			}
			alt = true
		default:
			return "", invalid
		}
	}
	if !ctrl || len(key) != 1 || !strings.Contains("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", key) {
		return "", invalid
	}
	chord := "Ctrl+"
	if alt {
		chord += "Alt+"
	}
	if shift {
		chord += "Shift+"
	}
	chord += key
	switch chord {
	case "Ctrl+A", "Ctrl+C", "Ctrl+X", "Ctrl+V", "Ctrl+Z", "Ctrl+Shift+Z", "Ctrl+Y":
		return "", fmt.Errorf("%s is reserved for editing", chord)
	}
	return chord, nil
}

func (c Config) Validate() error {
	if c.Version != Version {
		return fmt.Errorf("unsupported settings version %d", c.Version)
	}
	validate := func(root string) error {
		effective := c.Effective(root)
		for _, opt := range Options {
			if !slices.Contains(opt.Choices, effective[opt.ID]) {
				return fmt.Errorf("invalid %s", opt.Label)
			}
			delete(effective, opt.ID)
		}
		for _, id := range GoTools {
			if v := effective[id]; v != "" && !validPath(v) {
				return fmt.Errorf("%s must be an absolute path", id)
			}
			delete(effective, id)
		}
		delete(effective, "searchExclude")
		used := make(map[string]string)
		for _, cmd := range Commands {
			value := effective[cmd.ID]
			delete(effective, cmd.ID)
			key, err := Normalize(value)
			if err != nil {
				return fmt.Errorf("%s: %w", cmd.Label, err)
			}
			if key != value {
				return fmt.Errorf("invalid binding for %s", cmd.Label)
			}
			if key == "" {
				continue
			}
			if other := used[key]; other != "" {
				return fmt.Errorf("%s conflicts: %s and %s", key, other, cmd.Label)
			}
			used[key] = cmd.Label
		}
		if len(effective) != 0 {
			return fmt.Errorf("unknown setting")
		}
		return nil
	}
	if err := validate(""); err != nil {
		return err
	}
	for path := range c.Projects {
		if !validPath(path) {
			return fmt.Errorf("invalid project path")
		}
		if err := validate(path); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

func validPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}
