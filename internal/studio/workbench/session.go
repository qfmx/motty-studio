package workbench

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"time"

	"github.com/vivaui/viva/gfx"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
	"motty/internal/studio/settings"
	"motty/internal/studio/workspace"
)

type savedView struct {
	Path     string
	Position editor.Position
	Active   bool
}

type sessionLayout struct {
	Version, Side int
	Ratio         float32
	Groups        [2][]savedView
}

func (l sessionLayout) Validate() error {
	if l.Version != 1 || l.Side < 0 || l.Side > 1 || l.Ratio < 0 || l.Ratio > 1 {
		return fmt.Errorf("invalid or newer session")
	}
	for _, g := range l.Groups {
		seen := map[string]bool{}
		for _, v := range g {
			if !filepath.IsLocal(v.Path) || filepath.Clean(v.Path) != v.Path || seen[v.Path] {
				return fmt.Errorf("invalid session path")
			}
			seen[v.Path] = true
		}
	}
	return nil
}

type sessionData struct {
	file    *settings.File[sessionLayout]
	layout  sessionLayout
	opened  map[string]document.Opened
	drafts  *draftStore
	warning string
}

func loadSession(profile string, root workspace.Root, wake func()) sessionData {
	var s sessionData
	if profile == "" {
		return s
	}
	id := root.StorageID()
	if root.Path() != "" && id == "" {
		s.warning = "Folder identity changed; skipped session"
		return s
	}
	dir := filepath.Join(profile, "sessions", fmt.Sprintf("%x", sha256.Sum256([]byte(root.Path()+"\x00"+id))))
	s.drafts = openDraftStore(dir, root, wake)
	if root.Path() == "" {
		return s
	}
	s.file, s.layout = settings.OpenDebounced(filepath.Join(dir, "layout.json"), sessionLayout{Version: 1}, wake, time.Millisecond)
	if err := s.file.Err(); err != nil {
		s.warning = err.Error()
		return s
	}
	s.opened = map[string]document.Opened{}
	bytes := 0
	for _, group := range s.layout.Groups {
		for _, v := range group {
			if _, ok := s.opened[v.Path]; ok {
				continue
			}
			if bytes >= 128<<20 || len(s.opened) >= 500 {
				s.warning = "Session restore limit reached"
				return s
			}
			pin, err := root.Pin(v.Path)
			if err == nil {
				var o document.Opened
				o, err = document.OpenAt(pin, v.Path)
				pin.Close()
				if err == nil {
					s.opened[v.Path] = o
					bytes += len(o.Value)
				}
			}
			if err != nil {
				s.warning = "Skipped session file: " + err.Error()
			}
		}
	}
	return s
}

func (w *Workbench) restoreSession(s sessionData) {
	w.sessionFile = s.file
	w.drafts = s.drafts
	if s.warning != "" {
		w.files.status = s.warning
	}
	if len(s.opened) == 0 {
		return
	}
	first := true
	gs := &editorGroups{side: s.layout.Side, hits: make(map[gfx.ID]groupHit)}
	gs.divider.Ratio = s.layout.Ratio
	if gs.divider.Ratio < .1 || gs.divider.Ratio > .9 {
		gs.divider.Ratio = .5
	}
	for side, group := range s.layout.Groups {
		g := &gs.panes[side]
		var selected *openDocument
		for _, v := range group {
			o, ok := s.opened[v.Path]
			if !ok {
				continue
			}
			e := w.find(o.Version.Identity())
			if e == nil {
				if first {
					w.unobserveSource()
					w.resetDocuments(editor.Open(o))
					first = false
					e = w.openDocument
				} else {
					e = w.add(editor.Open(o))
				}
			}
			view := e.doc
			if side == 1 && gs.panes[0].views[e] != nil {
				view = e.doc.NewView()
			}
			view.Restore(v.Position)
			g.add(e, view)
			if v.Active {
				selected = e
			}
		}
		if selected != nil {
			g.current = selected
		}
	}
	if gs.panes[gs.side].current == nil {
		gs.side = 1 - gs.side
	}
	if gs.panes[1-gs.side].current != nil {
		w.groups = gs
	}
	w.activate(gs.panes[gs.side].current)
	w.applyEditorPreferences()
}

func (w *Workbench) sessionSnapshot() sessionLayout {
	l := sessionLayout{Version: 1}
	add := func(side int, e *openDocument, v *editor.Editor, active bool) {
		if rel, ok := under(w.projectPath(), e.doc.Path()); ok {
			l.Groups[side] = append(l.Groups[side], savedView{rel, v.Position(), active})
		}
	}
	if gs := w.groups; gs != nil {
		l.Side = gs.side
		l.Ratio = gs.divider.Ratio
		for side, g := range gs.panes {
			for _, e := range g.order {
				add(side, e, g.views[e], e == g.current)
			}
		}
	} else {
		for _, e := range w.entries {
			add(0, e, e.doc, e == w.openDocument)
		}
	}
	return l
}

func (w *Workbench) finishSession(clean bool) func() {
	f, d := w.sessionFile, w.drafts
	w.sessionFile = nil
	w.drafts = nil
	if clean && f != nil {
		f.Save(w.sessionSnapshot())
	}
	if d != nil && clean {
		d.submit(nil)
	}
	return func() {
		f.Close()
		if d != nil {
			d.close()
		}
	}
}
