package workbench

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"motty/internal/studio/document"
	"motty/internal/studio/workspace"
)

// Poll just expanded folders and open documents. Each poll is a complete
// reconciliation, so bursts, lost notifications and sleep need no event replay.
type diskWatch struct {
	job   windowJob[diskReport]
	timer *time.Timer
	due   time.Time
}

type diskReport struct {
	changed map[*openDocument]diskCheck
	dirs    map[string][]workspace.Entry
	err     error
}

type diskCheck struct {
	base      document.Version
	signature string
}

func (w *Workbench) stopWatch() {
	w.watch.job.stop()
	if w.watch.timer != nil {
		w.watch.timer.Stop()
	}
	w.watch = diskWatch{}
}

func (w *Workbench) MonitorFiles() { w.monitoring = true }
func (w *Workbench) watchDisk() {
	a := &w.watch
	if a.job.done != nil || w.files.busy || w.files.batch != nil || time.Now().Before(a.due) || w.files.wake == nil {
		return
	}
	files := map[*openDocument]document.Version{}
	for _, e := range w.entries {
		if e.doc.Path() != "" && e.writes.done == nil {
			files[e] = e.doc.Base()
		}
	}
	var dirs []string
	var root workspace.Root
	if t := w.folder.tree; t != nil && w.folder.current != nil {
		root = w.folder.current.Root()
		for _, n := range t.rows {
			if n.expanded && t.jobs[n] == nil {
				dirs = append(dirs, n.relative)
			}
		}
	}
	if len(files)+len(dirs) == 0 {
		return
	}
	startTimedJob(&a.job, w.files.wake, 30*time.Second, func(ctx context.Context) diskReport {
		r := diskReport{changed: map[*openDocument]diskCheck{}, dirs: map[string][]workspace.Entry{}}
		for e, v := range files {
			if ctx.Err() != nil {
				r.err = ctx.Err()
				return r
			}
			var stamp document.Stamp
			var err error
			if rel, ok := under(root.Path(), v.Path()); ok {
				pin, problem := root.Pin(rel)
				err = problem
				if err == nil {
					stamp, err = document.ReadStamp(pin, rel)
					pin.Close()
				}
			} else {
				var disk document.Opened
				disk, err = document.Open(v.Path())
				stamp = disk.Version.Stamp()
			}
			sig := ""
			if err != nil {
				sig = err.Error()
			} else if !v.Stamp().Matches(stamp) {
				sig = "changed:" + stamp.Fingerprint()
			}
			r.changed[e] = diskCheck{v, sig}
		}
		for _, rel := range dirs {
			list, err := root.ReadDirectory(ctx, rel)
			if err != nil {
				r.err = err
				continue
			}
			r.dirs[rel] = list
		}
		return r
	})
}

func (w *Workbench) wakeWatch() {
	a := &w.watch
	r, ok := a.job.poll()
	if !ok {
		return
	}
	if !w.files.busy && w.files.batch == nil {
		for _, e := range w.entries {
			c, ok := r.changed[e]
			if !ok || e.writes.done != nil || e.doc.Path() != c.base.Path() || !e.doc.DiskStamp().Matches(c.base.Stamp()) {
				continue
			}
			if c.signature != "" && e.diskNotice != c.signature && !slices.Contains(w.files.conflicts, e) {
				w.tabs.keep(e)
				w.files.conflicts = append(w.files.conflicts, e)
			}
			e.diskNotice = c.signature
		}
		if t := w.folder.tree; t != nil && len(t.jobs) == 0 && !t.view.Dragging() && !w.fileOp.open {
			for _, n := range t.rows {
				if list, ok := r.dirs[n.relative]; ok && n.expanded && !slices.EqualFunc(n.children, list, func(a treeNode, b workspace.Entry) bool { return a.Entry == b }) {
					t.collapse(n)
					t.expand(n)
					break
				}
			}
		}
		if r.err != nil {
			w.files.status = fmt.Sprintf("File monitor: %v (retrying)", r.err)
		}
	}
	a.due = time.Now().Add(2 * time.Second)
	if a.timer != nil {
		a.timer.Stop()
	}
	a.timer = time.AfterFunc(time.Until(a.due), w.files.wake)
}

// Project reads must stay below the pinned root even on a reload after a
// directory was externally replaced with a link. Non-project files retain
// their existing explicit-open semantics.
func (w *Workbench) diskReader(path string) func() (document.Opened, error) {
	if s := w.folder.current; s != nil {
		root := s.Root()
		if rel, ok := under(root.Path(), path); ok {
			return func() (document.Opened, error) {
				pin, err := root.Pin(rel)
				if err != nil {
					return document.Opened{}, err
				}
				defer pin.Close()
				return document.OpenAt(pin, rel)
			}
		}
	}
	return func() (document.Opened, error) { return document.Open(path) }
}

func under(base, path string) (string, bool) {
	if base == "" || path == "" {
		return "", false
	}
	rel, err := filepath.Rel(base, path)
	return rel, err == nil && filepath.IsLocal(rel)
}
