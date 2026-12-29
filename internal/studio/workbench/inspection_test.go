package workbench

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/dap"
)

func waitInspection(t *testing.T, w *Workbench, d *app.Driver) *debugInspection {
	t.Helper()
	waitDebug(t, w, d, "paused frame and variables", func() bool {
		p := w.debug.inspection
		return p != nil && w.debug.canControl(dap.Next) && p.threadQuery.done == nil &&
			p.stackQuery.done == nil && p.scopeQuery.done == nil && len(p.pending) == 0
	})
	p := w.debug.inspection
	if err := errors.Join(p.threadQuery.err, p.stackQuery.err, p.scopeQuery.err); err != nil {
		t.Fatal(err)
	}
	if p.frame() == nil || len(p.scopes) == 0 || p.scopes[0].query.err != nil {
		t.Fatalf("missing frame or scopes: frame=%+v, scopes=%v", p.frame(), p.scopes)
	}
	return p
}

func local(t *testing.T, p *debugInspection, name, value string) *variableNode {
	t.Helper()
	var labels []string
	for _, child := range p.scopes[0].children {
		v := child.variable
		if v.Name == name && (value == "" || v.Value == value) {
			return child
		}
		labels = append(labels, variableLabel(child))
	}
	t.Fatalf("missing %s=%s in %s: %v", name, value, p.frame().Name, labels)
	return nil
}

func breakAt(t *testing.T, w *Workbench, d *app.Driver, statement string) {
	t.Helper()
	shortcut(t, d, '2')
	offset := strings.Index(w.doc.Text(), statement)
	if offset < 0 {
		t.Fatalf("missing statement: %s", statement)
	}
	offset = utf8.RuneCountInString(w.doc.Text()[:offset])
	if err := d.SelectText(offset, offset); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(gfx.KeyF8, ui.Primary); err != nil {
		t.Fatal(err)
	}
}

func TestDelveVariableTree(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	file := w.doc.Path()
	w.closeDocuments(false)
	writeFile(t, file, `package main
import "fmt"
type box struct { Values []int }
func main() {
	data := box{Values: make([]int, 35)}
	data.Values[34] = 42
	fmt.Println(data)
}
`)
	w.OpenPath(file)
	waitFile(t, w, d)
	if err := d.Resize(1120, 1380); err != nil {
		t.Fatal(err)
	}
	drag(t, d, "Resize tool window", 0, -620)
	breakAt(t, w, d, "fmt.Println")
	click(t, d, "Debug")
	click(t, d, "Start Debugging")
	p := waitInspection(t, w, d)
	data := local(t, p, "data", "")
	if data.variable.Ref == 0 || data.expanded || data.children != nil {
		t.Fatal("a struct should be expandable but not preloaded")
	}
	click(t, d, "▸ "+variableLabel(data))
	waitInspection(t, w, d)
	if len(data.children) != 1 || data.children[0].variable.Name != "Values" {
		t.Fatalf("unexpected struct children: %v (%v)", data.children, data.query.err)
	}
	values := data.children[0]
	click(t, d, "▸ "+variableLabel(values))
	waitInspection(t, w, d)
	if len(values.children) != 32 || values.query.next != 32 {
		t.Fatalf("first slice page: %d, next %d, err %v", len(values.children), values.query.next, values.query.err)
	}
	click(t, d, "More variables")
	waitInspection(t, w, d)
	if len(values.children) != 35 || values.query.next != 0 || values.children[34].variable.Name != "[34]" || values.children[34].variable.Value != "42" {
		t.Fatalf("last slice page: %d, next %d, err %v", len(values.children), values.query.next, values.query.err)
	}
	click(t, d, "▾ "+variableLabel(data))
	if data.expanded {
		t.Fatal("collapse failed")
	}
	click(t, d, "Stop")
	waitDebug(t, w, d, "stop with expanded variables", func() bool { return w.debug.cancel == nil })
	if w.debug.inspection != nil {
		t.Fatal("stop retained variable handles")
	}
}

func TestDelveInspection(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	breakAt(t, w, d, "result :=")
	click(t, d, "Debug")
	click(t, d, "Start Debugging")
	p := waitInspection(t, w, d)
	if p.thread.ID != w.debug.state.Stop.ThreadID || len(p.frames) < 2 || !strings.HasSuffix(p.frames[0].Name, "main.sum") ||
		!strings.HasSuffix(p.frames[1].Name, "main.main") || w.doc.ExecutionLine() != 6 {
		t.Fatalf("unexpected initial stack for thread %d: %+v", p.thread.ID, p.frames)
	}
	for name, value := range map[string]string{"a": "2", "b": "3"} {
		arg := local(t, p, name, value)
		if arg.variable.Type != "int" || arg.variable.Ref != 0 {
			t.Fatalf("argument %s is not an int leaf: %+v", name, arg.variable)
		}
		visible := false
		for _, label := range d.Snapshot().Labels {
			if label.Value == name+": int = "+value {
				visible = true
			}
		}
		if !visible {
			t.Fatalf("argument %s was not painted", name)
		}
	}
	click(t, d, frameLabel(1, p.frames[1]))
	p = waitInspection(t, w, d)
	if p.frameIndex != 1 || w.doc.ExecutionLine() != 11 {
		t.Fatalf("caller navigation: frame=%d, line=%d", p.frameIndex, w.doc.ExecutionLine())
	}
	for _, item := range p.scopes[0].children {
		if item.variable.Name == "a" || item.variable.Name == "b" {
			t.Fatal("callee variables leaked into the caller")
		}
	}
	click(t, d, frameLabel(0, p.frames[0]))
	p = waitInspection(t, w, d)
	local(t, p, "a", "2")
	oldID, oldRef := p.stopID, p.scopes[0].variable.Reference
	click(t, d, "Step Over")
	p = waitInspection(t, w, d)
	if p.stopID == oldID || w.doc.ExecutionLine() != 7 {
		t.Fatal("step did not refresh the selected frame")
	}
	local(t, p, "result", "5")
	if _, err := p.session.Variables(t.Context(), oldID, oldRef, 0); !errors.Is(err, dap.ErrStaleStop) {
		t.Fatalf("old variable handle after step: %v", err)
	}
	click(t, d, "Step Out")
	p = waitInspection(t, w, d)
	if w.doc.ExecutionLine() == 11 {
		click(t, d, "Step Over")
		p = waitInspection(t, w, d)
	}
	if w.doc.ExecutionLine() != 12 {
		t.Fatalf("did not return to main: %+v", p.frame())
	}
	local(t, p, "answer", "5")
	click(t, d, "Continue")
	if w.debug.inspection != nil || w.doc.ExecutionLine() != 0 {
		t.Fatal("continue retained the inspection or execution marker")
	}
	waitDebug(t, w, d, "normal exit", func() bool { return w.debug.cancel == nil })
	if w.debug.state.Phase != dap.Ended || !w.debug.state.HasExitCode || w.debug.state.ExitCode != 0 || w.debug.inspection != nil {
		t.Fatalf("unexpected exit: %+v", w.debug.state)
	}
}
