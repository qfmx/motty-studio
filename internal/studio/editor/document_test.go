package editor

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/text"
)

func TestST017ViewsShareOnlyDocumentHistory(t *testing.T) {
	a := NewUntitled()
	d := a.Document
	a.buffer.Type("你好abc")
	a.buffer.SetSelection(text.Range{Start: 4, End: 1})
	source, _ := a.SourceSnapshot()
	b := d.NewView()
	if !b.Activate() || b.buffer != a.buffer || b.buffer.Caret() != 0 || !b.currentSource(source) {
		t.Fatal("second view did not borrow the same source with its own caret")
	}
	b.buffer.MoveTo(5, false)
	if !a.Activate() || a.buffer.Caret() != 1 || a.buffer.Selection() != (text.Range{Start: 1, End: 4}) {
		t.Fatal("lost backwards selection")
	}
	if !b.Activate() || b.buffer.Caret() != 5 {
		t.Fatal("second caret followed the first")
	}
	b.buffer.Type("文")
	if a.Text() != "你好abc文" || a.currentSource(source) {
		t.Fatal("view did not observe the new revision")
	}
	if !b.Detach() || d.active != nil {
		t.Fatal("view retained")
	}
	c := d.NewView()
	if !c.Dirty() || !c.buffer.Undo() || c.Text() != "你好abc" || !c.buffer.Undo() || c.Text() != "" || c.Dirty() || c.buffer.CanUndo() {
		t.Fatal("recreating a view duplicated or lost history")
	}
}

func TestST017PreeditIsNotCommitted(t *testing.T) {
	a, d := openScratch(t)
	b := a.Document.NewView()
	base, _ := a.SourceSnapshot()
	must(t, d.Compose("zhong"))
	must(t, d.Compose("中文"))
	if a.Revision() != base.Revision() || b.Activate() || b.Text() != base.Value {
		t.Fatal("preedit escaped to another view or advanced source")
	}
	if _, _, ok := a.Freeze(); ok {
		t.Fatal("preedit saved")
	}
	if !a.buffer.CancelComposition() || a.Dirty() || a.Revision() != base.Revision() || !b.Activate() {
		t.Fatal("cancel changed save point or revision")
	}
}

func TestST023RestoreViewportAfterLayout(t *testing.T) {
	e := NewUntitled()
	e.buffer.Type(strings.Repeat("中文 abc\n", 100))
	e.Restore(Position{Anchor: 0, Caret: 0, Y: 200})
	driver := openEditor(t, e)
	must(t, driver.Pump())
	if e.Position().Y != 200 || e.restoreScroll != nil {
		t.Fatal("viewport not restored", e.Position())
	}
}
