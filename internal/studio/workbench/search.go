package workbench

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/document"
	"motty/internal/studio/workspace"
	"motty/internal/workbench/icons"
)

type projectQuery struct {
	query
	Dir, Include, Exclude string
	Quick, Ignored        bool
}

type searchHit struct {
	path, context    string
	line, start, end int
	id               int
	revision         uint64
	stamp            document.Stamp
}

type searchPage struct {
	hits   []searchHit
	status string
	done   bool
}

type searchState struct {
	projectQuery
	open, focus bool
	cancel      context.CancelFunc
	pages       <-chan searchPage
	hits        []searchHit
	status      string
	list        ui.ListState
	index       int
}

type searchBuffer struct {
	id       int
	revision uint64
	text     string
}

func (s *searchState) stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.cancel = nil
	s.pages = nil
}

func (w *Workbench) startSearch(quick bool) {
	s := &w.search
	if s.Exclude == "" {
		s.Exclude = w.prefs.effective["searchExclude"]
	}
	s.stop()
	s.open = true
	s.focus = true
	s.Quick = quick
	s.hits = nil
	s.status = ""
	s.Pattern = ""
	if quick {
		w.runSearch()
	}
}

func (w *Workbench) runSearch() {
	s := &w.search
	s.stop()
	session := w.folder.current
	if session == nil {
		return
	}
	q := s.projectQuery
	root := session.Root()
	buffers := map[string]searchBuffer{}
	for _, e := range w.entries {
		if rel, ok := under(root.Path(), e.doc.Path()); ok {
			buffers[rel] = searchBuffer{e.docID, e.doc.Revision(), e.doc.Text()}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.hits = nil
	s.index = 0
	s.status = "Searching…"
	pages := make(chan searchPage, 4)
	s.pages = pages
	wake := w.files.wake
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(140 * time.Millisecond):
		}
		searchProject(ctx, root, q, buffers, func(p searchPage) bool {
			select {
			case <-ctx.Done():
				return false
			case pages <- p:
				wake()
				return true
			}
		})
	}()
}

func (w *Workbench) wakeSearch() {
	s := &w.search
	for {
		select {
		case p := <-s.pages:
			s.hits = append(s.hits, p.hits...)
			if p.done {
				s.status = p.status
				s.stop()
			}
		default:
			return
		}
	}
}

func matchesGlob(glob, name string) bool {
	for _, g := range strings.Split(glob, ",") {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		target := filepath.ToSlash(name)
		if !strings.Contains(g, "/") {
			target = filepath.Base(name)
		}
		if strings.HasPrefix(g, "**/") && matchesGlob(g[3:], name) {
			return true
		}
		if strings.HasSuffix(g, "/**") && strings.HasPrefix(target+"/", strings.TrimSuffix(g, "**")) {
			return true
		}
		if ok, _ := filepath.Match(filepath.FromSlash(g), filepath.FromSlash(target)); ok {
			return true
		}
	}
	return false
}

type ignoreRule struct {
	base, pattern string
	include, dir  bool
}

func searchProject(ctx context.Context, root workspace.Root, q projectQuery, buffers map[string]searchBuffer, emit func(searchPage) bool) {
	finish := func(status string) { emit(searchPage{done: true, status: status}) }
	re, err := q.compile()
	if err != nil && !q.Quick {
		finish(err.Error())
		return
	}
	dir := filepath.Clean(q.Dir)
	if strings.Contains("/"+strings.ToLower(filepath.ToSlash(dir))+"/", "/.git/") || !filepath.IsLocal(dir) {
		finish("Choose a project directory")
		return
	}
	if !q.Quick && q.Pattern == "" {
		finish("Enter text")
		return
	}
	count, binary, failed := 0, 0, 0
	var page []searchHit
	flush := func() bool {
		if len(page) == 0 {
			return true
		}
		ok := emit(searchPage{hits: page})
		page = nil
		return ok
	}
	add := func(h searchHit) bool {
		count++
		page = append(page, h)
		if count == 1 || len(page) >= 48 {
			if !flush() {
				return false
			}
		}
		return count < 1000
	}
	read := func(rel string) (document.Opened, error) {
		pin, err := root.Pin(rel)
		if err != nil {
			return document.Opened{}, err
		}
		defer pin.Close()
		return document.OpenAt(pin, rel)
	}
	var walk func(string, []ignoreRule) bool
	walk = func(folder string, rules []ignoreRule) bool {
		list, err := root.ReadDirectory(ctx, folder)
		if err != nil {
			failed++
			return true
		}
		if !q.Ignored {
			for _, e := range list {
				if e.Name == ".gitignore" && e.Type.IsRegular() {
					o, err := read(filepath.Join(folder, e.Name))
					if err == nil {
						for line := range strings.SplitSeq(o.Value, "\n") {
							line = strings.TrimSpace(line)
							if line != "" && !strings.HasPrefix(line, "#") {
								rules = append(rules, ignoreRule{folder, strings.TrimPrefix(strings.TrimSuffix(strings.TrimPrefix(line, "!"), "/"), "/"), strings.HasPrefix(line, "!"), strings.HasSuffix(line, "/")})
							}
						}
					}
					break
				}
			}
		}
		for _, e := range list {
			if ctx.Err() != nil {
				return false
			}
			rel := filepath.Join(folder, e.Name)
			if strings.EqualFold(e.Name, ".git") || matchesGlob(q.Exclude, rel) {
				continue
			}
			ignored := false
			for _, r := range rules {
				p, _ := filepath.Rel(r.base, rel)
				if (!r.dir || e.Type.IsDir()) && matchesGlob(r.pattern, p) {
					ignored = !r.include
				}
			}
			if ignored {
				continue
			}
			if e.Type.IsDir() {
				if !walk(rel, rules) {
					return false
				}
				continue
			}
			if !e.Type.IsRegular() || q.Include != "" && !matchesGlob(q.Include, rel) {
				continue
			}
			h := searchHit{path: rel}
			if q.Quick {
				if fuzzy(rel, q.Pattern) && !add(h) {
					return false
				}
				continue
			}
			var value string
			if buf, ok := buffers[rel]; ok {
				value = buf.text
				h.id, h.revision = buf.id, buf.revision
			} else {
				o, err := read(rel)
				if err != nil {
					failed++
					continue
				}
				value = o.Value
				h.stamp = o.Version.Stamp()
			}
			if strings.ContainsRune(value, 0) {
				binary++
				continue
			}
			line, prev := 1, 0
			for _, m := range q.matches(re, value, 100001) {
				if ctx.Err() != nil {
					return false
				}
				line += strings.Count(value[prev:m[0]], "\n")
				prev = m[0]
				h.line = line
				h.start, h.end = m[0], m[1]
				lo, hi := max(0, m[0]-75), min(len(value), m[0]+100)
				h.context = strings.Clone(strings.ToValidUTF8(strings.ReplaceAll(value[lo:hi], "\n", " "), ""))
				if !add(h) {
					return false
				}
			}
		}
		return true
	}
	walk(dir, nil)
	flush()
	status := fmt.Sprintf("%d matches · %d binary · %d unreadable / over limit", count, binary, failed)
	if count >= 1000 {
		status += " · first 1,000 only"
	}
	finish(status)
}

func (w *Workbench) openHit(h searchHit) {
	if w.folder.current == nil || w.files.busy {
		return
	}
	if h.line == 0 {
		w.openTreePath(h.path, false)
		return
	}
	root := w.folder.current.Root()
	stale := func() { w.files.status = "Search result changed; search again" }
	show := func(e *openDocument) {
		w.showDocument(e, h.start, false)
		if e == w.openDocument {
			e.doc.SelectBytes(h.start, h.end)
		}
	}
	for _, e := range w.entries {
		if sameFilePath(e.doc.Path(), filepath.Join(root.Path(), h.path)) {
			if h.id != 0 && e.docID == h.id && e.doc.Revision() == h.revision || h.id == 0 && !e.doc.Dirty() && e.doc.DiskStamp().Matches(h.stamp) {
				show(e)
			} else {
				stale()
			}
			return
		}
	}
	if h.id != 0 {
		stale()
		return
	}
	w.runFile("Open search result", func() fileResult {
		pin, err := root.Pin(h.path)
		if err != nil {
			return fileResult{err: err}
		}
		defer pin.Close()
		o, err := document.OpenAt(pin, h.path)
		return fileResult{err: err, after: func() {
			if !o.Version.Stamp().Matches(h.stamp) {
				stale()
				return
			}
			w.applyOpened(fileResult{opened: &o, offset: h.start})
			if w.doc.Path() == o.Version.Path() {
				w.doc.SelectBytes(h.start, h.end)
			}
		}}
	})
}

func (w *Workbench) searchView() {
	s := &w.search
	if !s.open {
		return
	}
	title := "Project Search"
	if s.Quick {
		title = "Quick Open"
	}
	ui.Modal(&s.open, title, ui.ModalSpec{Width: 760}, func() {
		before := s.projectQuery
		field := ui.TextField(&s.Pattern, title, "Search…").Icon(icons.Search).FillWidth().OnKey(func(e gfx.KeyEvent) gfx.EventResult {
			if len(s.hits) == 0 || e.Release {
				return gfx.EventResult{}
			}
			switch e.Key {
			case gfx.KeyUp:
				s.index = max(0, s.index-1)
			case gfx.KeyDown:
				s.index = min(len(s.hits)-1, s.index+1)
			case gfx.KeyEnter:
				h := s.hits[s.index]
				s.stop()
				s.open = false
				w.openHit(h)
			default:
				return gfx.EventResult{}
			}
			s.list.ScrollIntoView(s.index)
			return gfx.EventResult{Handled: true, Repaint: true}
		})
		if s.focus {
			field.RequestFocus()
			s.focus = false
		}
		ui.Row().Height(32).Gap(8).Children(func() {
			if !s.Quick {
				s.options()
			}
			ui.Checkbox(&s.Ignored, "Include ignored")
		})
		ui.Row().Height(32).Gap(6).Children(func() {
			ui.TextField(&s.Dir, "Directory", "Directory").Grow(1)
			ui.TextField(&s.Include, "Include", "*.go,*.mod").Grow(1)
			ui.TextField(&s.Exclude, "Exclude", "Exclude").Grow(1)
		})
		if before != s.projectQuery {
			w.runSearch()
		}
		ui.Text(s.status).FontSize(12)
		ui.List(&s.list, len(s.hits), func(row ui.ListRow) {
			h := s.hits[row.Index]
			row.Element.Height(28).Children(func() {
				label := h.path
				if !s.Quick && row.Index > 0 && s.hits[row.Index-1].path == h.path {
					label = "    ↳"
				}
				if row.Index == s.index {
					label = "› " + label
				}
				if !s.Quick {
					label = fmt.Sprintf("%s:%d   %s", label, h.line, h.context)
				}
				icon, _ := fileGlyph(h.path)
				if ui.Button(label).Icon(icon).TextStart().Small().Ghost().FillWidth().Tooltip(h.path).Clicked() {
					s.open = false
					ui.After(func() { w.openHit(h) })
				}
			})
		}).Height(min(300, ui.PageBounds().Height-250)).FillWidth().Scrollbars().Label("Search results")
	}, func() {
		if ui.Button("Cancel search").Outline().Clicked() {
			s.stop()
			s.status = "Cancelled"
		}
		if ui.Button("Search").Clicked() {
			w.runSearch()
		}
	})
	if !s.open {
		s.stop()
	}
}
