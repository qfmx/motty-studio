package workbench

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
	"motty/internal/studio/dap"
)

func TestBreakpointGutterForm(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	open := func() {
		g := requireHit(t, d, "Breakpoint gutter").Bounds
		if err := d.ClickButton(g.X+g.Width/2, g.Y+9, gfx.PointerButtonSecondary); err != nil {
			t.Fatal(err)
		}
	}
	open()
	click(t, d, "Condition")
	if err := d.Type("a == 2"); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Cancel")
	if w.points.count != 0 {
		t.Fatal("cancel modified breakpoint store")
	}
	open()
	click(t, d, "Breakpoint action")
	click(t, d, "Log")
	if !requireHit(t, d, "Apply Line").Disabled {
		t.Fatal("empty template accepted")
	}
	click(t, d, "Log message")
	if err := d.Type("值 {a}"); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Apply Line")
	if w.points.count != 1 || w.points.files[""].points[0].spec.LogMessage != "值 {a}" {
		t.Fatal(w.points)
	}
	open()
	if w.bpView.kind != "Log" || w.bpView.condition != "" {
		t.Fatal(w.bpView)
	}
	click(t, d, "Cancel")
}

func TestDelveEvaluateWatchSetValue(t *testing.T) {
	for _, memory := range []bool{false, true} {
		name := "register-arguments"
		if memory {
			name = "addressable-arguments"
		}
		t.Run(name, func(t *testing.T) { testWriteSum(t, memory) })
	}
}

func testWriteSum(t *testing.T, memory bool) {
	w, d := openDelveFixture(t, testedDelve(t))
	if memory {
		// Force a memory reload instead of Go/amd64's ADDQ BX, AX, even at -N.
		path, source := w.doc.Path(), w.doc.Text()
		w.closeDocuments(false)
		writeFile(t, path, strings.Replace(source, "result := a + b", "result := read(&a) + read(&b)", 1)+"\nfunc read(x *int) int { return *x }\n")
		openPointFile(t, w, d, path)
	}
	if err := d.Resize(1300, 1100); err != nil {
		t.Fatal(err)
	}
	drag(t, d, "Resize tool window", 0, -360)
	breakAt(t, w, d, "result :=")
	click(t, d, "Debug")
	click(t, d, "Start Debugging")
	p := waitInspection(t, w, d)
	waitValue := func(id int, want string) {
		t.Helper()
		waitDebug(t, w, d, "evaluation", func() bool {
			e := p.results[id]
			if e == nil || e.job.done != nil {
				return false
			}
			if want == "" {
				if e.err == nil {
					t.Fatal("expected scope error")
				}
			} else if e.err != nil || e.root == nil || e.root.variable.Value != want {
				t.Fatalf("want %q, got %+v (%v)", want, e.root, e.err)
			}
			return true
		})
	}
	click(t, d, "Evaluate Expression")
	click(t, d, "Expression")
	if err := d.Type("a+b"); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Evaluate")
	waitValue(0, "5")
	click(t, d, "Copy Value")
	if d.Clipboard() != "5" {
		t.Fatal(d.Clipboard())
	}
	click(t, d, "Add to Watch")
	waitValue(1, "5")
	click(t, d, frameLabel(1, p.frames[1]))
	waitValue(1, "")
	click(t, d, frameLabel(0, p.frames[0]))
	waitValue(1, "5")
	waitInspection(t, w, d)
	click(t, d, "Evaluate Expression")
	click(t, d, "Evaluate")
	waitValue(0, "5")
	click(t, d, "Variables")
	click(t, d, "Set Value")
	if p.editing != local(t, p, "a", "2") {
		t.Fatal("wrong variable selected")
	}
	click(t, d, "New value")
	if err := d.SelectText(0, 1); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("7"); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Apply Value")
	if w.debug.canControl(dap.Next) {
		t.Fatal("step allowed during write")
	}
	waitDebug(t, w, d, "write", func() bool { return !w.debug.writeLocked() })
	if w.debug.message != "" {
		t.Fatal(w.debug.message)
	}
	waitInspection(t, w, d)
	local(t, p, "a", "7")
	waitValue(0, "10")
	waitValue(1, "10")
	click(t, d, "Step Over")
	p = waitInspection(t, w, d)
	result := local(t, p, "result", "").variable.Value
	if result != "10" {
		if memory || result != "5" {
			t.Fatalf("unexpected result %s", result)
		}
		t.Log("DBG-06 release limitation: register arguments retained their original value despite successful DAP write")
	}
	waitValue(1, "10")
	click(t, d, "Continue")
	waitDebug(t, w, d, "exit", func() bool { return w.debug.cancel == nil })
	var output string
	for _, out := range w.debug.state.Output {
		if out.Category == "stdout" {
			output += out.Text
		}
	}
	if !strings.HasSuffix("\n"+strings.TrimSpace(output), "\n"+result) || len(w.watches.entries) != 1 || w.debug.inspection != nil {
		t.Fatal(w.debug.state)
	}
}

func TestDelveConditionalAndLogPoints(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	file := w.doc.Path()
	w.closeDocuments(false)
	writeFile(t, file, "package main\nimport \"fmt\"\nfunc main(){fmt.Println(sum(1,3),sum(2,3))}\n")
	sum := filepath.Join(filepath.Dir(file), "sum.go")
	writeFile(t, sum, "package main\nfunc sum(a,b int)int{\n result:=a+b\n return result\n}\n")
	openPointFile(t, w, d, sum)
	breakAt(t, w, d, "result:=")
	id := w.doc.Breakpoints()[0].ID
	openPointFile(t, w, d, file)
	change := func(condition, message string) {
		w.applyBreakpoint(sourceKey(sum), id, dap.SourceBreakpoint{Line: 3, Condition: condition, LogMessage: message})
	}
	change("a == 2", "")
	w.startDebug()
	p := waitInspection(t, w, d)
	local(t, p, "a", "2")
	change("a == 4", "")
	waitDebug(t, w, d, "condition-only update", func() bool { return w.debug.canControl(dap.Continue) })
	click(t, d, "Continue")
	waitDebug(t, w, d, "exit", func() bool { return w.debug.cancel == nil })
	for _, condition := range []string{"", "a == 2"} {
		change(condition, "sum({a}, {b}) = {a+b}")
		w.startDebug()
		waitDebug(t, w, d, "logpoints", func() bool {
			if w.debug.state.Stop != nil {
				t.Fatal("logpoint paused", w.debug.state)
			}
			return w.debug.cancel == nil
		})
		var log string
		for _, out := range w.debug.state.Output {
			if out.Line == 3 && sameFilePath(filepath.Clean(out.Path), sum) {
				log += out.Text
			}
		}
		first := 0
		if condition == "" {
			first = 1
		}
		if strings.Count(log, "sum(2, 3) = 5") != 1 || strings.Count(log, "sum(1, 3) = 4") != first {
			t.Fatalf("condition %q: %+v", condition, w.debug.state)
		}
	}
}

func TestWatchListEditsAndAttachGate(t *testing.T) {
	w, d := openDelveFixture(t, filepath.Join(t.TempDir(), "not-installed.exe"))
	click(t, d, "Debug")
	if !requireHit(t, d, "Attach to Process…").Disabled {
		t.Fatal("unsafe attach is enabled")
	}
	click(t, d, "Watch")
	click(t, d, "Add Watch")
	click(t, d, "Watch input")
	if err := d.Type("len(items)"); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Save Watch")
	click(t, d, "Disable")
	click(t, d, "Edit")
	click(t, d, "Watch input")
	if err := d.SelectText(0, 10); err != nil {
		t.Fatal(err)
	}
	if err := d.Type("x"); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Save Watch")
	if got := w.watches.entries[0]; !got.disabled || got.expression != "x" || got.revision != 3 {
		t.Fatal(got)
	}
	click(t, d, "Enable")
	click(t, d, "Remove")
	if len(w.watches.entries) != 0 {
		t.Fatal(w.watches)
	}
	for range maxWatches {
		if !w.watches.save(0, "x") {
			t.Fatal("below limit")
		}
	}
	if w.watches.save(0, "x") {
		t.Fatal("over limit")
	}
}

func TestDelveSetStructScalars(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	file := w.doc.Path()
	w.closeDocuments(false)
	writeFile(t, file, `package main
import "fmt"
type Box struct { Flag bool; Ratio float64; Number int; Text string }
func main(){
 data:=Box{Text:"safe"}
 fmt.Println(&data)
}
`)
	openPointFile(t, w, d, file)
	breakAt(t, w, d, "fmt.Println")
	w.startDebug()
	for i, value := range []string{"true", "2.5", "7"} {
		p := waitInspection(t, w, d)
		node := local(t, p, "data", "")
		if node.children == nil {
			p.loadVariables(node)
			waitInspection(t, w, d)
		}
		if len(node.children) != 4 || node.children[3].variable.Writable() {
			t.Fatal(node.children)
		}
		field := node.children[i]
		if field.parent != node.variable.Ref {
			t.Fatal(field)
		}
		p.editing = field
		w.setValue(p, field, value)
		if !w.debug.writeLocked() {
			t.Fatal("did not submit", field.variable)
		}
		waitDebug(t, w, d, "set field", func() bool { return !w.debug.writeLocked() })
		if w.debug.message != "" {
			t.Fatal(w.debug.message)
		}
		p = waitInspection(t, w, d)
		refreshed := local(t, p, "data", "")
		p.loadVariables(refreshed)
		waitInspection(t, w, d)
		if len(refreshed.children) != 4 || refreshed.children[i].variable.Value != value {
			t.Fatalf("%s: refreshed value not %s: %s", field.variable.Name, value, refreshed.variable.Value)
		}
	}
	waitInspection(t, w, d)
	w.debugControl(dap.Continue)
	waitDebug(t, w, d, "exit", func() bool { return w.debug.cancel == nil })
	for _, out := range w.debug.state.Output {
		if strings.Contains(out.Text, "{true 2.5 7 safe}") {
			return
		}
	}
	t.Fatal(w.debug.state.Output)
}

func TestUnknownWriteRequiresNewSession(t *testing.T) {
	w, _ := openWorkbench(t, DefaultLayout())
	reply := make(chan error, 1)
	reply <- context.DeadlineExceeded
	w.debug.write = windowJob[error]{cancel: func() {}, done: reply}
	w.debug.inspection = &debugInspection{frameIndex: 0, frames: []dap.StackFrame{{ID: 1}}, scopes: []*variableNode{{parent: 12}}}
	w.pollWrite()
	if w.debug.inspection != nil || !w.debug.writeLocked() || !strings.Contains(w.debugStatus(), "unknown") {
		t.Fatal("ambiguous write allowed reuse of old handles")
	}
}
