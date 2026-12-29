package workbench

import (
	"context"
	"path/filepath"
	"slices"

	"motty/internal/studio/dap"
)

const (
	maxVariableNodes = 512
	maxVariableDepth = 12
)

type pageReply[T any] struct {
	page dap.Page[T]
	err  error
}

type pageQuery[T any] struct {
	windowJob[pageReply[T]]
	err       error
	next      int
	truncated bool
}

func (q *pageQuery[T]) load(wake func(), fetch func(context.Context) (dap.Page[T], error)) {
	q.err = nil
	startWindowJob(&q.windowJob, wake, func(ctx context.Context) pageReply[T] {
		page, err := fetch(ctx)
		return pageReply[T]{page, err}
	})
}

func (q *pageQuery[T]) take() ([]T, bool) {
	reply, ok := q.poll()
	if !ok {
		return nil, false
	}
	q.err = reply.err
	if q.err == nil {
		q.next, q.truncated = reply.page.Next, reply.page.Truncated
	}
	return reply.page.Items, true
}

type variableNode struct {
	variable dap.Variable
	parent   int
	depth    int // zero for a scope
	expanded bool
	children []*variableNode
	query    pageQuery[dap.Variable]
}

// Frame IDs and variable references may be reused even on the next step.
// Each pause owns its jobs, and changing selection discards the child jobs.
type debugInspection struct {
	session *dap.Session
	stopID  uint64
	wake    func()

	threads     []dap.Thread
	thread      dap.Thread
	threadQuery pageQuery[dap.Thread]
	frames      []dap.StackFrame
	frameIndex  int
	stackQuery  pageQuery[dap.StackFrame]
	scopes      []*variableNode
	scopeQuery  pageQuery[dap.Scope]
	pending     map[*variableNode]bool
	nodes       int
	generation  uint64
	results     map[int]*evaluation
	expression  string
	editing     *variableNode
	setOpen     bool
	newValue    string
}

func newInspection(s *dap.Session, stop *dap.Stop, wake func()) *debugInspection {
	p := &debugInspection{session: s, stopID: stop.ID, wake: wake, frameIndex: -1, pending: make(map[*variableNode]bool)}
	if stop.HasThread {
		p.thread = dap.Thread{ID: stop.ThreadID, Name: "Stopped thread"}
	}
	p.threadQuery.load(wake, func(ctx context.Context) (dap.Page[dap.Thread], error) {
		return s.Threads(ctx, stop.ID)
	})
	return p
}

func (p *debugInspection) clearScopes() {
	p.generation++
	for _, e := range p.results {
		e.job.stop()
	}
	p.results = nil
	p.editing, p.setOpen, p.newValue = nil, false, ""
	p.scopeQuery.stop()
	p.scopeQuery = pageQuery[dap.Scope]{}
	for node := range p.pending {
		node.query.stop()
	}
	clear(p.pending)
	p.nodes, p.scopes = 0, nil
}

func (p *debugInspection) selectThread(thread dap.Thread) {
	p.clearScopes()
	p.stackQuery.stop()
	p.stackQuery = pageQuery[dap.StackFrame]{}
	p.thread, p.frames, p.frameIndex = thread, nil, -1
	p.loadStack()
}

func (p *debugInspection) loadStack() {
	thread, start := p.thread.ID, p.stackQuery.next
	p.stackQuery.load(p.wake, func(ctx context.Context) (dap.Page[dap.StackFrame], error) {
		return p.session.StackTrace(ctx, p.stopID, thread, start)
	})
}

func (p *debugInspection) frame() *dap.StackFrame {
	if p == nil || p.frameIndex < 0 {
		return nil
	}
	return &p.frames[p.frameIndex]
}

func (p *debugInspection) selectFrame(index int) {
	p.clearScopes()
	p.frameIndex = index
	id := p.frames[index].ID
	p.scopeQuery.load(p.wake, func(ctx context.Context) (dap.Page[dap.Scope], error) {
		return p.session.Scopes(ctx, p.stopID, id)
	})
}

func (p *debugInspection) loadVariables(node *variableNode) {
	if node.query.done != nil || node.variable.Ref == 0 || node.depth >= maxVariableDepth || p.nodes >= maxVariableNodes {
		return
	}
	node.expanded = true
	if len(p.pending) >= 8 {
		node.query.err = dap.ErrBusy
		return
	}
	p.pending[node] = true
	ref, start := node.variable.Reference, node.query.next
	node.query.load(p.wake, func(ctx context.Context) (dap.Page[dap.Variable], error) {
		return p.session.Variables(ctx, p.stopID, ref, start)
	})
}

func (p *debugInspection) poll() {
	if threads, ok := p.threadQuery.take(); ok {
		p.threads = threads
		// An adapter can omit threadId on a stop, or omit the stopped
		// goroutine from a limited list. Prefer the explicit stop if present.
		if p.thread.Name != "" {
			i := slices.IndexFunc(threads, func(t dap.Thread) bool { return t.ID == p.thread.ID })
			if i < 0 {
				p.threads = append([]dap.Thread{p.thread}, threads...)
			} else {
				p.thread = threads[i]
			}
		} else if len(threads) != 0 {
			p.thread = threads[0]
		}
		if len(p.threads) != 0 {
			p.selectThread(p.thread)
		}
	}
	if frames, ok := p.stackQuery.take(); ok && len(frames) != 0 {
		p.frames = append(p.frames, frames...)
		if p.frameIndex < 0 {
			p.selectFrame(0)
		}
	}
	if scopes, ok := p.scopeQuery.take(); ok {
		for _, scope := range scopes {
			node := &variableNode{variable: dap.Variable{Name: scope.Name, Reference: scope.Reference}}
			p.scopes = append(p.scopes, node)
			if !scope.Expensive && len(p.pending) == 0 {
				p.loadVariables(node)
			}
		}
	}
	for node := range p.pending {
		items, ok := node.query.take()
		if !ok {
			continue
		}
		delete(p.pending, node)
		if node.query.err != nil {
			continue
		}
		if node.children == nil {
			node.children = make([]*variableNode, 0, len(items))
		}
		for _, item := range items {
			if p.nodes >= maxVariableNodes {
				node.query.truncated = true
				break
			}
			node.children = append(node.children, &variableNode{variable: item, parent: node.variable.Ref, depth: node.depth + 1})
			p.nodes++
		}
	}
}

func (w *Workbench) clearInspection() {
	if p := w.debug.inspection; p != nil {
		p.threadQuery.stop()
		p.stackQuery.stop()
		p.clearScopes()
		w.debug.inspection = nil
		w.doc.SetExecutionLine(0)
	}
}

func (w *Workbench) syncInspection() {
	d := &w.debug
	stop := d.state.Stop
	if d.writeUnknown || stop == nil || d.control.done != nil || !d.session.IsPaused(stop.ID) {
		w.clearInspection()
		return
	}
	if d.inspection == nil || d.inspection.stopID != stop.ID {
		w.clearInspection()
		d.inspection = newInspection(d.session, stop, w.files.wake)
	}
	d.inspection.poll()
	d.inspection.syncWatches(&w.watches)
	w.showFrame()
}

func (w *Workbench) showFrame() {
	f := w.debug.inspection.frame()
	if f == nil || f.Line < 1 || f.Source.SourceReference != 0 || !sameFilePath(filepath.Clean(f.Source.Path), w.doc.Path()) {
		w.doc.SetExecutionLine(0)
		return
	}
	if !w.doc.Dirty() && w.doc.ExecutionLine() != f.Line {
		if !w.doc.SetExecutionLine(f.Line) {
			w.doc.SetExecutionLine(0)
		}
	}
}
