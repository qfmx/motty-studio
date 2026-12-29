package editor

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/document"
	"motty/internal/workbench/icons"
)

func historyIcon(forward bool) gfx.Icon {
	x := func(v float32) float32 {
		if forward {
			return 24 - v
		}
		return v
	}
	return gfx.Icon{ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound, Commands: []gfx.PathCommand{
		gfx.MoveTo(x(9), 4), gfx.LineTo(x(3), 10), gfx.LineTo(x(9), 16), gfx.MoveTo(x(3), 10), gfx.LineTo(x(14), 10), gfx.CubicTo(x(19), 10, x(21), 13, x(21), 19)}}
}

var undoIcon, redoIcon = historyIcon(false), historyIcon(true)

// Actions and Source can be placed independently by the workbench. The
// standalone editor uses the exact same controls above its canvas.
func (s *Editor) Actions(busy bool) bool {
	clicked := func(label, hint string, icon gfx.Icon, disabled bool) bool {
		return ui.Button(label).Icon(icon).IconOnly().Size(26, 26).Shrink(0).Ghost().Tooltip(hint).Disabled(disabled).Clicked()
	}
	locked := busy || s.Composing() || s.active != s
	undo := clicked("Undo", "Undo  Ctrl+Z", undoIcon, locked || !s.buffer.CanUndo())
	redo := clicked("Redo", "Redo  Ctrl+Y", redoIcon, locked || !s.buffer.CanRedo())
	smaller := clicked("A−", "Decrease editor font size", icons.Minus, s.snapshot.FontSize <= minFontSize)
	larger := clicked("A+", "Increase editor font size", icons.Plus, s.snapshot.FontSize >= maxFontSize)
	switch {
	case undo:
		s.buffer.Undo()
		s.sourceChanged()
	case redo:
		s.buffer.Redo()
		s.sourceChanged()
	case smaller:
		s.zoom(-2)
	case larger:
		s.zoom(2)
	default:
		return false
	}
	return true
}

func (s *Editor) Coordinates() (line, column int) {
	p := text.PositionAt(s.Text(), s.Position().Caret)
	return p.Line + 1, p.Column + 1
}

func (s *Document) Encoding() (encoding, ending string) {
	encoding = "UTF-8"
	if s.format.BOM {
		encoding += " BOM"
	}
	switch s.format.DefaultEnding {
	case document.CRLF:
		ending = "CRLF"
	case document.CR:
		ending = "CR"
	default:
		ending = "LF"
	}
	return
}

// EmptyHint is painted inside the existing editor, never as a second input
// target. The first keystroke or composition immediately hides it.
type EmptyHint struct{ Action, Keys string }

func (s *Editor) drawEmptyHints(d *ui.DrawContext) {
	if len(s.EmptyHints) == 0 || d.Rect.Width < 345 || d.Rect.Height < 235 {
		return
	}
	x, y := d.Rect.X+d.Rect.Width/2, d.Rect.Y+d.Rect.Height/2-65
	c, theme := d.Canvas, d.Theme
	c.DrawIcon(icons.CodeXml, gfx.Rect{X: x - 19, Y: y - 16, Width: 38, Height: 38}, theme.MutedForeground.WithAlpha(.55))
	y += 40
	for _, hint := range s.EmptyHints {
		if hint.Keys == "" {
			continue
		}
		r := gfx.Rect{X: x - 113, Y: y, Width: 120, Height: 21}
		c.Label(hint.Action, r, gfx.TextStyle{Size: 13, Color: theme.MutedForeground})
		r.X = x + 15
		r.Width = 104
		c.Rounded(r, 4, theme.Muted)
		c.LabelCenter(hint.Keys, r, gfx.TextStyle{Size: 12, Color: theme.Foreground})
		y += 28
	}
}
