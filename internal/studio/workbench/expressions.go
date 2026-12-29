package workbench

import (
	"context"
	"errors"
	"slices"
	"time"

	"motty/internal/studio/dap"
)

const maxWatches = 32

type watch struct {
	id, revision int
	expression   string
	disabled     bool
}

// Definitions outlive debug sessions but never leave this workspace.
type watchList struct {
	entries []watch
	nextID  int
	open    bool
	editID  int
	input   string
}

func (l *watchList) save(id int, expr string) bool {
	if dap.ValidateExpression(expr) != nil {
		return false
	}
	if id == 0 {
		if len(l.entries) >= maxWatches {
			return false
		}
		l.nextID++
		l.entries = append(l.entries, watch{id: l.nextID, revision: 1, expression: expr})
		return true
	}
	for i, item := range l.entries {
		if item.id == id {
			l.entries[i].expression = expr
			l.entries[i].revision++
			return true
		}
	}
	return false
}

type evaluation struct {
	watch
	generation uint64
	job        windowJob[evalReply]
	root       *variableNode
	err        error
}

type evalReply struct {
	value dap.Variable
	err   error
}

// Every selection owns fresh mailboxes. Cancelling an entry also releases
// its entire expansion tree and any pending page requests from the budget.
func (p *debugInspection) dropResult(id int) {
	e := p.results[id]
	if e == nil {
		return
	}
	e.job.stop()
	var release func(*variableNode)
	release = func(node *variableNode) {
		node.query.stop()
		delete(p.pending, node)
		for _, child := range node.children {
			release(child)
			p.nodes--
		}
	}
	if e.root != nil {
		release(e.root)
	}
	delete(p.results, id)
}

func (p *debugInspection) evaluate(item watch) {
	if p.frame() == nil {
		return
	}
	p.dropResult(item.id)
	if p.results == nil {
		p.results = make(map[int]*evaluation)
	}
	e := &evaluation{watch: item, generation: p.generation}
	p.results[item.id] = e
	frameID := p.frame().ID
	kind := "watch"
	if item.id == 0 {
		kind = "repl"
	}
	startTimedJob(&e.job, p.wake, 2*time.Second, func(ctx context.Context) evalReply {
		v, err := p.session.Evaluate(ctx, p.stopID, frameID, item.expression, kind)
		return evalReply{v, err}
	})
}

func (p *debugInspection) syncWatches(l *watchList) {
	if p.frame() == nil {
		return
	}
	active := 0
	for id, e := range p.results {
		if e.generation != p.generation || id != 0 && !slices.Contains(l.entries, e.watch) {
			p.dropResult(id)
			continue
		}
		if r, ok := e.job.poll(); ok {
			e.err = r.err
			if r.err == nil {
				e.root = &variableNode{variable: r.value, depth: 1}
			}
		}
		if id != 0 && e.job.done != nil {
			active++
		}
	}
	for _, item := range l.entries {
		if active >= 2 {
			break
		}
		if !item.disabled && p.results[item.id] == nil {
			p.evaluate(item)
			active++
		}
	}
}

func (w *Workbench) watchChanged() {
	if p := w.debug.inspection; p != nil {
		p.syncWatches(&w.watches)
	}
}

func (d *debugState) writeLocked() bool { return d.write.done != nil || d.writeUnknown }

func (w *Workbench) setValue(p *debugInspection, node *variableNode, value string) {
	d := &w.debug
	if p == nil || d.inspection != p || p.frame() == nil || node != p.editing || node == nil || node.parent <= 0 || !node.variable.ValidLiteral(value) || !d.state.Capabilities.SetVariable || d.writeLocked() || !p.session.IsPaused(p.stopID) {
		return
	}
	d.message = ""
	startTimedJob(&d.write, w.files.wake, 3*time.Second, func(ctx context.Context) error {
		return p.session.SetVariable(ctx, p.stopID, node.parent, node.variable, value)
	})
}

func (w *Workbench) pollWrite() {
	d := &w.debug
	err, ok := d.write.poll()
	if !ok {
		return
	}
	p := d.inspection
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, dap.ErrClosed) {
		d.writeUnknown = true
		w.clearInspection()
		return
	}
	if p == nil || p.editing == nil {
		return
	}
	p.editing = nil
	if err != nil {
		d.message = err.Error()
		return
	}
	manual := p.results[0]
	p.selectFrame(p.frameIndex)
	if manual != nil {
		p.evaluate(manual.watch)
	}
	p.syncWatches(&w.watches)
}
