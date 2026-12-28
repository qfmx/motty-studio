package editor

import (
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
)

func openScratch(t *testing.T) (*Editor, *app.Driver) {
	t.Helper()
	s := NewScratch()
	return s, openEditor(t, s)
}

func openEditor(t *testing.T, s *Editor) *app.Driver {
	t.Helper()
	first := true
	page := ui.NewPage(ui.PageConfig{View: func() {
		ui.Column().Fill().Children(func() { s.View(first, false) })
		first = false
	}})
	d, err := app.NewDriver(desktop.Configure(page, app.Config{Width: 640, Height: 480}), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func chord(t *testing.T, d *app.Driver, modifiers gfx.Modifiers, key rune) {
	t.Helper()
	handled, err := d.ShortcutChord(modifiers, key)
	must(t, err)
	if !handled {
		t.Fatalf("unhandled chord %v+%c", modifiers, key)
	}
}

func TestIMEPreeditCommitUndoAndRedo(t *testing.T) {
	s, d := openScratch(t)
	start := s.buffer.RuneIndex(strings.Index(sampleGo, "Studio"))
	end := start + len("Studio")
	must(t, d.SelectText(start, end))
	must(t, d.Compose("zhongwen"))
	if marked, ok := s.buffer.Composition(); !ok || marked != (text.Range{Start: start, End: start + len("zhongwen")}) {
		t.Fatalf("preedit not marked at the replacement range: %+v (active=%v)", marked, ok)
	}
	if got := s.buffer.CommittedString(); got != sampleGo {
		t.Fatalf("preedit changed the committed buffer: %q", got)
	}

	want := strings.Replace(sampleGo, "Studio", "中文🙂", 1)
	must(t, d.Type("中文🙂"))
	if got := s.buffer.String(); got != want {
		t.Fatalf("IME commit = %q; want %q", got, want)
	}
	if _, active := s.buffer.Composition(); active {
		t.Fatal("composition remained active after committing")
	}
	if got := s.buffer.Caret(); got != start+3 {
		t.Fatalf("caret after CJK/emoji = %d, want %d", got, start+3)
	}
	chord(t, d, ui.Primary, 'z')
	if got := s.buffer.String(); got != sampleGo {
		t.Fatalf("undo should restore the original selection in one step: %q", got)
	}
	if got := s.buffer.Selection(); got != (text.Range{Start: start, End: end}) {
		t.Fatalf("undo did not restore selection: %+v", got)
	}
	chord(t, d, ui.Primary|ui.Shift, 'z')
	if got := s.buffer.String(); got != want {
		t.Fatalf("redo did not restore the committed edit: %q", got)
	}
}

func TestPointerAndKeyboardSelectionAcrossChineseAndEmoji(t *testing.T) {
	s, d := openScratch(t)
	must(t, d.SelectText(0, s.buffer.RuneCount()))
	must(t, d.Type("A你好🙂Z\n"))
	point := func(index int) (float32, float32) {
		must(t, d.SelectText(index, index))
		bounds, ok := s.code.CaretBounds()
		if !ok {
			t.Fatalf("no caret drawn at %d", index)
		}
		return bounds.X, bounds.Y + bounds.Height/2
	}
	startX, startY := point(1)
	endX, endY := point(4)
	must(t, d.Press(startX, startY, gfx.PointerButtonPrimary))
	must(t, d.Move(endX, endY))
	must(t, d.Release(endX, endY, gfx.PointerButtonPrimary))
	if got := s.buffer.Selection(); got != (text.Range{Start: 1, End: 4}) {
		t.Fatalf("drag selection = %+v, want [1,4)", got)
	}
	must(t, d.Key(gfx.KeyLeft, gfx.ModifierShift))
	if got := s.buffer.Selection(); got != (text.Range{Start: 1, End: 3}) {
		t.Fatalf("Shift+Left should remove the whole emoji from the selection: %+v", got)
	}
	must(t, d.Type("测试"))
	if got := s.buffer.String(); got != "A测试🙂Z\n" {
		t.Fatalf("replacement changed unselected characters: %q", got)
	}
}

func TestGoTabAndNewlinePreserveEditorFocus(t *testing.T) {
	s, d := openScratch(t)
	must(t, d.SelectText(0, s.buffer.RuneCount()))
	must(t, d.Type("func main() {"))
	must(t, d.Key(gfx.KeyEnter, 0))
	if got := s.buffer.String(); got != "func main() {\n\t" {
		t.Fatalf("Go block indentation = %q", got)
	}
	must(t, d.Key(gfx.KeyTab, 0))
	must(t, d.Type("// 中文"))
	if got := s.buffer.String(); got != "func main() {\n\t\t// 中文" {
		t.Fatalf("Tab changed focus or did not indent: %q", got)
	}
}
