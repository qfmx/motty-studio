package settings

import (
	"errors"
	"slices"
)

const RecentLimit = 20

type Project struct {
	Path   string `json:"path"`
	Pinned bool   `json:"pinned,omitempty"`
}

type History struct {
	Version  int       `json:"version"`
	Projects []Project `json:"projects"`
}

func (h History) Validate() error {
	if h.Version != Version {
		return errors.New("unsupported history version")
	}
	seen := make(map[string]bool)
	count := 0
	for _, p := range h.Projects {
		if !validPath(p.Path) || seen[p.Path] {
			return errors.New("invalid or duplicate recent project")
		}
		seen[p.Path] = true
		if !p.Pinned {
			count++
		}
	}
	if count > RecentLimit {
		return errors.New("too many recent projects")
	}
	return nil
}

// Keep most-recently visited first; pinning must not count as a visit.
func limited(entries []Project) History {
	n := 0
	entries = slices.DeleteFunc(entries, func(p Project) bool {
		if p.Pinned {
			return false
		}
		n++
		return n > RecentLimit
	})
	return History{Version: Version, Projects: entries}
}

// Paths come from workspace.Inspect. A relocated entry can collide with an
// existing destination; keep a single entry and preserve either pin.
func (h History) Relocate(old, path string) History {
	next := make([]Project, 1, len(h.Projects)+1)
	next[0].Path = path
	for _, p := range h.Projects {
		if p.Path == old || p.Path == path {
			next[0].Pinned = next[0].Pinned || p.Pinned
			continue
		}
		next = append(next, p)
	}
	return limited(next)
}

func (h History) Visit(path string) History { return h.Relocate(path, path) }

func (h History) Pin(path string, pinned bool) History {
	entries := slices.Clone(h.Projects)
	for i, p := range entries {
		if p.Path == path {
			entries[i].Pinned = pinned
			break
		}
	}
	return limited(entries)
}

func (h History) Remove(path string) History {
	h.Projects = slices.DeleteFunc(slices.Clone(h.Projects), func(p Project) bool { return p.Path == path })
	return h
}

func (h History) ClearRecent() History {
	h.Projects = slices.DeleteFunc(slices.Clone(h.Projects), func(p Project) bool { return !p.Pinned })
	return h
}
