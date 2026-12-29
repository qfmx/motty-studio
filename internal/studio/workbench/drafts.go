package workbench

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
	"motty/internal/studio/workspace"
)

type recovery struct {
	Version    int
	Time       time.Time
	Path, Base string
	Revision   uint64
	Text       string
	Format     document.Format
	Endings    []byte
	file       string
	disk       *document.Opened
}

type draftStore struct {
	dir, prefix   string
	private       bool
	queue         chan map[int]recovery
	done          chan struct{}
	errors        chan error
	timer         *time.Timer
	next          time.Time
	pending       []recovery
	warning       string
	open, compare bool
	last          map[int]recovery
}

func openDraftStore(dir string, root workspace.Root, wake func()) *draftStore {
	d := &draftStore{dir: filepath.Join(dir, "drafts"), prefix: fmt.Sprintf("%d-%s-", os.Getpid(), rand.Text()), queue: make(chan map[int]recovery, 1), done: make(chan struct{}), errors: make(chan error, 1)}
	files, err := os.ReadDir(d.dir)
	if err != nil && !os.IsNotExist(err) {
		d.warning = err.Error()
	}
	for _, f := range files {
		var pid int
		if _, err := fmt.Sscanf(f.Name(), "%d-", &pid); err != nil || pid < 1 || !strings.HasSuffix(f.Name(), ".json") || !f.Type().IsRegular() || workspace.ProcessAlive(pid) {
			continue
		}
		path := filepath.Join(d.dir, f.Name())
		info, err := f.Info()
		if err != nil || info.Size() > 96<<20 {
			d.warning = "Skipped oversize draft"
			continue
		}
		data, err := os.ReadFile(path)
		var r recovery
		if err != nil || json.Unmarshal(data, &r) != nil || r.Version != 1 || len(r.Endings) != strings.Count(r.Text, "\n") || r.Path != "" && !filepath.IsLocal(r.Path) {
			d.warning = "Unreadable draft preserved: " + f.Name()
			continue
		}
		if _, err := r.Format.Encode(r.Text, r.Endings); err != nil || r.Format.DefaultEnding > document.CR {
			d.warning = "Invalid recovery data preserved: " + f.Name()
			continue
		}
		r.file = path
		if r.Path != "" && root.Path() != "" {
			if pin, err := root.Pin(r.Path); err == nil {
				o, err := document.OpenAt(pin, r.Path)
				pin.Close()
				if err == nil {
					r.disk = &o
				}
			}
		}
		d.pending = append(d.pending, r)
	}
	go d.run(wake)
	return d
}

func (d *draftStore) write(path string, r recovery) error {
	if err := os.MkdirAll(d.dir, 0700); err != nil {
		return err
	}
	if !d.private {
		info, err := os.Lstat(d.dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("invalid recovery directory")
		}
		if err := protectDrafts(d.dir); err != nil {
			return err
		}
		d.private = true
	}
	f, err := os.CreateTemp(d.dir, ".draft-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	return err
}

// Each submission describes all live drafts. One writer orders publication and
// deletion so a delayed write can never resurrect a discarded revision.
func (d *draftStore) run(wake func()) {
	defer close(d.done)
	written := map[int]recovery{}
	report := func(err error) {
		select {
		case d.errors <- err:
			if wake != nil {
				wake()
			}
		default:
		}
	}
	path := func(id int) string { return filepath.Join(d.dir, fmt.Sprintf("%s%d.json", d.prefix, id)) }
	for snapshots := range d.queue {
		for id, r := range snapshots {
			if old, ok := written[id]; ok && old.Revision == r.Revision && old.Path == r.Path && old.Base == r.Base {
				continue
			}
			if err := d.write(path(id), r); err != nil {
				report(err)
				continue
			}
			written[id] = r
			if r.file != "" {
				if err := os.Remove(r.file); err != nil && !os.IsNotExist(err) {
					report(err)
				}
			}
		}
		for id := range written {
			if _, ok := snapshots[id]; !ok {
				if err := os.Remove(path(id)); err != nil && !os.IsNotExist(err) {
					report(err)
					continue
				}
				delete(written, id)
			}
		}
	}
}

func (d *draftStore) submit(s map[int]recovery) {
	select {
	case <-d.queue:
	default:
	}
	d.queue <- s
	d.last = s
}

func (d *draftStore) close() {
	if d.timer != nil {
		d.timer.Stop()
	}
	close(d.queue)
	<-d.done
}

func (w *Workbench) snapshotDrafts(now time.Time) {
	d := w.drafts
	if d == nil {
		return
	}
	select {
	case err := <-d.errors:
		d.warning = err.Error()
	default:
	}
	if now.Before(d.next) {
		return
	}
	d.next = now.Add(time.Second)
	if d.timer != nil {
		d.timer.Stop()
	}
	if w.files.wake != nil {
		d.timer = time.AfterFunc(time.Second, w.files.wake)
	}
	snapshots := map[int]recovery{}
	if w.prefs.effective["snapshots"] == "On" {
		for _, e := range w.entries {
			if !e.doc.Dirty() {
				continue
			}
			old, ok := d.last[e.docID]
			if e.doc.Composing() {
				if ok {
					snapshots[e.docID] = old
				}
				continue
			}
			rel, _ := under(w.projectPath(), e.doc.Path())
			if !filepath.IsLocal(rel) {
				rel = ""
			}
			base := e.doc.DiskStamp().RecoveryKey()
			if ok && old.Revision == e.doc.Revision() && old.Base == base && old.Path == rel {
				snapshots[e.docID] = old
				continue
			}
			if draft, ok := e.doc.Snapshot(); ok {
				snapshots[e.docID] = recovery{Version: 1, Time: now, Path: rel, Base: base, Revision: e.doc.Revision(), Text: draft.Value, Format: draft.Format, Endings: draft.Endings, file: e.recovered}
			}
		}
	}
	if len(snapshots) > 0 || len(d.last) > 0 {
		d.submit(snapshots)
	}
}

func (w *Workbench) draftsChanged() {
	if w.drafts != nil {
		w.drafts.next = time.Time{}
		w.snapshotDrafts(time.Now())
	}
}

func (w *Workbench) recoverDraft(r recovery, copyOnly bool) {
	var e *openDocument
	if !copyOnly && r.disk != nil && r.disk.Version.Stamp().RecoveryKey() == r.Base {
		e = w.find(r.disk.Version.Identity())
		if e == nil {
			e = w.add(editor.Open(*r.disk))
		} else if e.doc.Dirty() || !e.doc.DiskStamp().Matches(r.disk.Version.Stamp()) {
			e = nil
		}
	}
	if e == nil {
		e = w.add(editor.NewUntitled())
	}
	w.activate(e)
	e.recovered = r.file
	e.doc.RestoreDraft(document.Draft{Value: r.Text, Endings: r.Endings, Format: r.Format})
	w.drafts.next = time.Time{}
	w.snapshotDrafts(time.Now())
	if copyOnly {
		w.save(e, true)
	}
}

func (w *Workbench) recoveryView() {
	d := w.drafts
	if d == nil || len(d.pending) == 0 || w.files.busy || w.files.batch != nil || w.files.comparing {
		return
	}
	r := d.pending[0]
	d.open = true
	label := r.Path
	if label == "" {
		label = "Untitled"
	}
	if r.disk == nil || r.disk.Version.Stamp().RecoveryKey() != r.Base {
		label += " · no matching disk version, restore as a copy"
	}
	ui.Modal(&d.open, "Recover unsaved draft", ui.ModalSpec{Width: 660, Description: label + " · " + r.Time.Local().Format(time.RFC1123)}, func() {
		ui.Text(fmt.Sprintf("Revision %d · %d bytes", r.Revision, len(r.Text)))
		if d.compare {
			ui.Scroll().Height(165).Children(func() {
				ui.Column().Children(func() {
					if r.disk != nil {
						ui.Text("Disk: " + r.disk.Value)
					}
					ui.Text("Draft: " + r.Text)
				})
			})
		}
	}, func() {
		if ui.Button("Compare").Ghost().Clicked() {
			d.compare = !d.compare
		}
		if ui.Button("Later").Outline().Clicked() {
			d.open = false
		}
		if ui.Button("Discard").Danger().Clicked() {
			d.open = false
			ui.After(func() { w.runFile("Discard draft", func() fileResult { return fileResult{err: os.Remove(r.file)} }) })
		}
		copyOnly := ui.Button("Save As").Outline().Clicked()
		if ui.Button("Restore").Clicked() || copyOnly {
			d.open = false
			ui.After(func() { w.recoverDraft(r, copyOnly) })
		}
	})
	if !d.open {
		d.pending = d.pending[1:]
		d.compare = false
	}
}
