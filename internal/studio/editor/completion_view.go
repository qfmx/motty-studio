package editor

import (
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

const (
	completionWidth   = 304
	completionRow     = 25
	maxCompletionRows = 6
	completionPad     = 4
)

func completionRect(view, caret gfx.Rect, count int) (gfx.Rect, int) {
	// A partially visible caret still has a valid anchor. A caret outside the
	// source viewport must not leave a panel floating over an unrelated row.
	if caret.Bottom() <= view.Y || caret.Y >= view.Bottom() || caret.X < view.X-1 || caret.X > view.Right() {
		return gfx.Rect{}, 0
	}
	rows := min(count, maxCompletionRows)
	below := view.Bottom() - caret.Bottom() - 2
	above := caret.Y - view.Y - 2
	flip := below < float32(rows*completionRow+2*completionPad) && above > below
	room := below
	if flip {
		room = above
	}
	rows = min(rows, int(room-2*completionPad)/completionRow)
	width := min(float32(completionWidth), view.Width)
	if rows <= 0 || width <= 0 {
		return gfx.Rect{}, 0
	}
	height := float32(rows*completionRow + 2*completionPad)
	x := min(max(caret.X, view.X), view.Right()-width)
	y := caret.Bottom() + 2
	if flip {
		y = caret.Y - 2 - height
	}
	return gfx.Rect{X: x, Y: y, Width: width, Height: height}, rows
}

func (s *Editor) drawCompletion(canvas *gfx.Canvas, theme *gfx.Theme, viewport gfx.Rect, parts gfx.Scope) {
	c := &s.completion
	if !c.pending || len(c.items) == 0 {
		return
	}
	c.rows = 0
	caret, ok := s.code.CaretBounds()
	if !ok {
		return
	}
	bounds, rows := completionRect(viewport, caret, len(c.items))
	if rows == 0 {
		return
	}
	c.rows = rows
	first := min(max(c.chosen-rows/2, 0), len(c.items)-rows)
	// Paint after CodeEditor, in its viewport, above page text but below Viva
	// menus and dialogs. The options never take focus from the native editor.
	canvas.PushLayer(uint16(ui.LayerPaneChrome))
	defer canvas.PopLayer()
	canvas.RoundedBorder(bounds, theme.Metrics.RadiusControl, 1, theme.Border, theme.Popover)
	canvas.Container(bounds, gfx.RoleListBox, "Code completions")
	inner := bounds.Inset(gfx.All(completionPad))
	for i, item := range c.items[first : first+rows] {
		index := first + i
		row := gfx.Rect{X: inner.X, Y: inner.Y + float32(i*completionRow), Width: inner.Width, Height: completionRow}
		id := parts.At(completionPart(index))
		foreground := theme.PopoverForeground
		if index == c.chosen {
			canvas.Rounded(row, 3, theme.Accent)
			foreground = theme.AccentForeground
		} else if canvas.Hovered() == id {
			canvas.Rounded(row, 3, theme.Hover)
		}
		label := row.Inset(gfx.Insets{Left: 6, Right: 6})
		if item.Detail != "" && row.Width >= 172 {
			detail := label
			detail.Width = min(75, label.Width/3)
			detail.X = label.Right() - detail.Width
			label.Width -= detail.Width + 6
			canvas.LabelEllipsis(item.Detail, detail, gfx.TextStyle{Size: 11, Color: foreground}, id)
		}
		canvas.LabelEllipsis(item.Label, label, gfx.TextStyle{Size: 13, Color: foreground}, id)
		canvas.HitWithOptions(id, row, item.Label, gfx.HitOptions{
			Role: gfx.RoleOption, SkipFocus: true, Cursor: gfx.PointerCursorHand,
			Selected: index == c.chosen, PosInSet: int32(index + 1), SetSize: int32(len(c.items)), Description: item.Detail,
		})
	}
}
