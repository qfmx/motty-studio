package workbench

import (
	"context"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/document"
	"motty/internal/studio/workspace"
)

// One tree per project generation. Only expanded directories retain children;
// the flattened slice is rebuilt on structural changes, never on scroll.
type projectTree struct {
	root    *treeNode
	rows    []*treeNode
	nextID  int
	view    ui.TreeState
	focus   bool
	jobs    map[*treeNode]*windowJob[directoryResult]
	list    func(context.Context, string) ([]workspace.Entry, error)
	wake    func()
	locate  string
	retried string
}

type treeNode struct {
	workspace.Entry
	id, depth int
	relative  string
	parent    *treeNode
	expanded  bool
	children  []treeNode
	err       error
}

type directoryResult struct {
	children []treeNode
	err      error
}

func newProjectTree(root workspace.Root, wake func()) *projectTree {
	t := &projectTree{
		root: &treeNode{Entry: workspace.Entry{Name: root.Name(), Type: fs.ModeDir}, relative: "."},
		jobs: make(map[*treeNode]*windowJob[directoryResult]), list: root.ReadDirectory, wake: wake,
	}
	t.view.RowHeight = 25
	t.view.Indent = 14
	t.view.DisplayDepth = func(depth int) int { return min(6, depth) }
	t.view.Key = func(i int) int { return t.rows[i].id }
	t.view.Node = t.node
	t.view.Label = func(i int) string { return t.rows[i].Name }
	t.rows = []*treeNode{t.root}
	t.view.Select(0)
	t.expand(t.root)
	return t
}

func (t *projectTree) stop() {
	if t == nil {
		return
	}
	for _, job := range t.jobs {
		job.stop()
	}
	clear(t.jobs)
}

func (t *projectTree) selected() *treeNode {
	if i := t.view.Selected(); i >= 0 && i < len(t.rows) {
		return t.rows[i]
	}
	return t.root
}

func (t *projectTree) flatten(selected *treeNode) {
	clear(t.rows)
	t.rows = t.rows[:0]
	var add func(*treeNode)
	add = func(n *treeNode) {
		t.rows = append(t.rows, n)
		for i := range n.children {
			add(&n.children[i])
		}
	}
	add(t.root)
	t.view.Select(max(0, slices.Index(t.rows, selected)))
}

func (t *projectTree) expand(n *treeNode) {
	n.expanded, n.err = true, nil
	job := new(windowJob[directoryResult])
	t.jobs[n] = job
	read, relative, depth := t.list, n.relative, n.depth+1
	startWindowJob(job, t.wake, func(ctx context.Context) directoryResult {
		entries, err := read(ctx, relative)
		if err != nil {
			return directoryResult{err: err}
		}
		// Build the paths off the window thread as well. Only the window
		// attaches these nodes to a parent and assigns their stable row keys.
		children := make([]treeNode, len(entries))
		for i, entry := range entries {
			if i%256 == 0 && ctx.Err() != nil {
				return directoryResult{err: ctx.Err()}
			}
			children[i] = treeNode{Entry: entry, depth: depth, relative: filepath.Join(relative, entry.Name)}
		}
		return directoryResult{children: children}
	})
}

// Detach descendant mailboxes before dropping their rows. A blocked OS call
// may still return, but cannot reopen a collapsed or refreshed subtree.
func (t *projectTree) collapse(n *treeNode) {
	for pending, job := range t.jobs {
		for p := pending; p != nil; p = p.parent {
			if p == n {
				job.stop()
				delete(t.jobs, pending)
				break
			}
		}
	}
	n.expanded, n.children, n.err = false, nil, nil
	t.flatten(n)
}

func (t *projectTree) toggle(n *treeNode) {
	t.locate = ""
	if n.expanded {
		t.collapse(n)
	} else {
		t.expand(n)
	}
	t.view.Select(slices.Index(t.rows, n))
	t.focus = true
}

func (t *projectTree) refresh() {
	t.locate = ""
	n := t.selected()
	if !n.Type.IsDir() {
		n = n.parent
	}
	t.collapse(n)
	t.expand(n)
	t.focus = true
}

func (w *Workbench) wakeTree() {
	t := w.folder.tree
	if t == nil || len(t.jobs) == 0 {
		return
	}
	selected := t.selected()
	changed := false
	for n, job := range t.jobs {
		result, ready := job.poll()
		if !ready {
			continue
		}
		changed = true
		delete(t.jobs, n)
		if result.err != nil {
			n.expanded, n.err = false, result.err
			w.files.status = "Cannot list " + n.relative + ": " + result.err.Error() + ". Expand to retry."
			continue
		}
		n.children = result.children
		for i := range n.children {
			t.nextID++
			n.children[i].id, n.children[i].parent = t.nextID, n
		}
	}
	if changed {
		t.flatten(selected)
		if t.locate != "" {
			w.continueLocate()
		}
	}
}

func (w *Workbench) locateDocument() {
	t := w.folder.tree
	rel, err := filepath.Rel(w.projectPath(), w.doc.Path())
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		w.files.status = "Current document is not a file in this project."
		return
	}
	t.locate, t.retried = rel, ""
	w.continueLocate()
}

// Resume one path at a time, without scanning siblings recursively. Refresh
// a missing child once to include a newly saved file in an already open folder.
func (w *Workbench) continueLocate() {
	t := w.folder.tree
	if !sameFilePath(filepath.Join(w.projectPath(), t.locate), w.doc.Path()) {
		t.locate = ""
		return
	}
	n := t.root
	for part := range strings.SplitSeq(t.locate, string(filepath.Separator)) {
		if n.err != nil {
			w.files.status = "Cannot locate through " + n.relative + ": " + n.err.Error() + ". Expand to retry."
			t.locate = ""
			return
		}
		if !n.Type.IsDir() {
			w.files.status = "Folder changed. Refresh the project tree."
			t.locate = ""
			return
		}
		if t.jobs[n] != nil {
			return
		}
		if !n.expanded {
			t.expand(n)
			return
		}
		index := slices.IndexFunc(n.children, func(child treeNode) bool { return sameFilePath(child.Name, part) })
		if index < 0 {
			if t.retried != n.relative {
				t.retried = n.relative
				t.collapse(n)
				t.expand(n)
				return
			}
			w.files.status = "File not found in project: " + t.locate
			t.locate = ""
			return
		}
		n = &n.children[index]
	}
	t.locate = ""
	t.view.Select(slices.Index(t.rows, n))
	t.focus = true
	w.files.status = "Located " + n.relative
}

func (w *Workbench) chooseTreeNode(n *treeNode, preview bool) {
	t := w.folder.tree
	t.locate = ""
	if n.Type.IsDir() {
		t.toggle(n)
		return
	}
	if !n.Type.IsRegular() {
		w.files.status = "Links and special files are not opened from the project tree."
		return
	}
	w.openTreePath(n.relative, preview)
}

func (w *Workbench) openTreePath(rel string, preview bool) {
	// Use the ST-017 open mailbox and registry. A tree row only has a relative
	// name; unlike a native file picker it never grants access outside the root.
	root := w.folder.current.Root()
	path := filepath.Join(root.Path(), rel)
	if w.requested == path {
		if !preview {
			w.previewRequest = false
		}
		return
	}
	w.cancelOpen()
	if e := w.find(document.Identity{Path: path}); e != nil {
		w.showDocument(e, 0, preview)
		return
	}
	w.requested = path
	w.previewRequest = preview
	w.files.status = "Opening…"
	startWindowJob(&w.reading, w.files.wake, func(context.Context) fileResult {
		pinned, err := root.Pin(rel)
		if err != nil {
			return fileResult{err: err}
		}
		defer pinned.Close()
		opened, err := document.OpenAt(pinned, rel)
		return fileResult{opened: &opened, err: err}
	})
}
