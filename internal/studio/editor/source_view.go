package editor

import (
	"strings"

	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
)

const (
	minFontSize = 10
	maxFontSize = 26

	breakpointWidth = 22
	executionWidth  = 6
)

const (
	verticalScrollPart = iota
	horizontalScrollPart
	breakpointPart
	firstFoldPart
	firstCompletionPart
)

// Fold and completion hits share the editor scope, using alternate indices.
func foldPart(line int) int { return firstFoldPart + 2*line }

func completionPart(index int) int { return firstCompletionPart + 2*index }

func isFoldPart(part int) bool { return part >= firstFoldPart && (part-firstFoldPart)%2 == 0 }

func (s *Editor) zoom(delta float32) {
	first, last := s.code.VisibleLines()
	line := s.caretLine() - 1
	if line >= first && line <= last {
		s.code.Reveal(s.buffer.ByteOffset(s.buffer.Caret()))
	}
	s.snapshot.FontSize = min(maxFontSize, max(minFontSize, s.snapshot.FontSize+delta))
}

// drawSource uses Viva's layout for both the dots and the click-to-source
// conversion. The Canvas adapter adds one hit for the empty breakpoint lane;
// otherwise we would need a transparent GutterMarker for every source line.
func (s *Editor) drawSource(d *ui.DrawContext) {
	parts := s.canvas.Parts()
	snapshot := s.snapshot
	snapshot.ID, snapshot.Label = d.Node.ID, d.Label
	snapshot.Value = s.buffer.String()
	snapshot.Caret = s.buffer.ByteOffset(s.buffer.Caret())
	selection := s.buffer.Selection()
	snapshot.SelectionStart, snapshot.SelectionEnd = s.buffer.ByteOffset(selection.Start), s.buffer.ByteOffset(selection.End)
	if s.active != s {
		s.followEdits()
		snapshot.ShowCaret = false
		snapshot.Caret = s.buffer.ByteOffset(s.selection.End)
		snapshot.SelectionStart = s.buffer.ByteOffset(min(s.selection.Start, s.selection.End))
		snapshot.SelectionEnd = s.buffer.ByteOffset(max(s.selection.Start, s.selection.End))
	}
	snapshot.ScrollbarID, snapshot.HorizontalScrollbarID = parts.At(verticalScrollPart), parts.At(horizontalScrollPart)

	theme, canvas := d.Theme, d.Canvas
	cellWidth, cellHeight := canvas.MonoCellSize(snapshot.FontSize, snapshot.MonoFace)
	s.gutterLayout = components.CodeEditorGutter{
		Inset: theme.Metrics.TextInsetX(), Marker: breakpointWidth, Fold: 16, FoldLast: true,
		LineNumberPadding: cellWidth,
	}
	snapshot.Gutter = &s.gutterLayout
	s.syncDebug()
	composition, composing := s.buffer.Composition()
	if composing {
		snapshot.CompositionStart = s.buffer.ByteOffset(composition.Start)
		snapshot.CompositionEnd = s.buffer.ByteOffset(composition.End)
	}
	if !composing {
		s.syncFolds(snapshot.Value)
	}
	folded, markers := s.foldSnapshot(parts)
	switch {
	case composing && len(markers) > 0 && text.LineCount(snapshot.Value) != text.LineCount(s.buffer.CommittedString()):
		// A multi-line preedit can change the visible line numbers, but must
		// not mutate the committed fold state.
		folded, markers = nil, nil
	case !composing && len(folded) > 0:
		if s.folds.UnfoldContaining(strings.Count(snapshot.Value[:snapshot.Caret], "\n")) {
			folded, markers = s.foldSnapshot(parts)
		}
	}
	snapshot.FoldedLines, snapshot.FoldMarkers = folded, markers
	s.debug.decorate(&snapshot, theme, composing)
	s.decorateDiagnostics(theme)
	s.sourceFocused = canvas.WindowActive() && canvas.Focused() == snapshot.ID
	if s.completion.pending && (!s.sourceFocused || !s.completionCurrent()) {
		s.DismissCompletion()
	}
	s.completion.rows = 0

	s.gutter = gfx.Rect{}
	before := len(canvas.HitTexts())
	// Blend the editor into its pane instead of drawing a second input box.
	surface := *theme
	surface.Input = theme.Background
	surface.Ring = theme.Background
	surface.Metrics.RadiusControl = 0
	if theme.Background.Red < .5 {
		surface.Foreground = gfx.RGB24(0xbcbec4)
		surface.MutedForeground = gfx.RGB24(0x7a8290)
	}
	s.code.Paint(canvas, surface, d.Rect, snapshot)
	if snapshot.Value == "" && !composing {
		s.drawEmptyHints(d)
	}
	if p := s.restoreScroll; p != nil {
		s.restoreScroll = nil
		s.code.SetScrollX(p.X)
		s.code.SetScrollY(p.Y)
		canvas.RequestFrame()
	}
	if composing || len(canvas.HitTexts()) == before {
		return
	}
	content := canvas.HitTexts()[before].Bounds
	rows := s.code.LineCount()
	for _, fold := range snapshot.FoldedLines {
		rows -= fold.LastLine - fold.Header
	}
	// Match Viva's unwrapped baseline spacing to clip the lane above the
	// empty space after EOF. OffsetAtY does the actual row-to-source lookup.
	lineHeight := max(cellHeight, float32(int(snapshot.FontSize*1.5+0.5)))
	s.gutter = gfx.Rect{
		X: d.Rect.X + s.gutterLayout.Inset + executionWidth, Y: content.Y, Width: breakpointWidth,
		Height: max(0, min(content.Height, float32(rows)*lineHeight-s.code.ScrollY())),
	}
	canvas.HitWithOptions(parts.At(breakpointPart), s.gutter, "Breakpoint gutter", gfx.HitOptions{
		Role: gfx.RoleGroup, Cursor: gfx.PointerCursorHand, SkipFocus: true,
	})
	s.drawCompletion(canvas, theme, content, parts)
}

func (d *debugLines) decorate(snapshot *components.CodeEditorSnapshot, theme *gfx.Theme, composing bool) {
	d.decorations = components.CodeEditorDecorations{GutterWidth: executionWidth}
	snapshot.Decorations = &d.decorations
	if composing {
		return
	}
	d.markers = d.markers[:0]
	for _, bp := range d.breakpoints {
		color := theme.Danger
		switch bp.State {
		case BreakpointPending:
			color.Alpha *= 0.6
		case BreakpointRejected:
			color = theme.MutedForeground
		case BreakpointDisabled:
			color = theme.MutedForeground
			color.Alpha *= 0.45
		}
		d.markers = append(d.markers, components.CodeEditorGutterMarker{Line: bp.displayLine() - 1, Color: color})
	}
	snapshot.GutterMarkers = d.markers
	if line := d.execution - 1; line >= 0 {
		color := theme.WarningColor()
		d.bar[0] = components.CodeEditorGutterBar{Line: line, Fill: color}
		d.decorations.GutterBars = d.bar[:]
		if d.span[0].End > d.span[0].Start {
			color.Alpha *= 0.22
			d.mark[0] = components.CodeEditorMarkLayer{Spans: d.span[:], Color: color}
			snapshot.MarkLayers = d.mark[:]
		}
	}
}

func (s *Editor) syncFolds(value string) {
	if s.snapshot.Language == "go" {
		s.folds.Sync(value, s.lexer.foldRanges)
	}
}

func (s *Editor) foldSnapshot(parts gfx.Scope) ([]components.CodeEditorFoldRange, []components.CodeEditorFoldMarker) {
	return s.folds.Snapshot("", "", func(line int) gfx.ID { return parts.At(foldPart(line)) }, nil)
}

func (s *Editor) pointer(event gfx.PointerEvent) gfx.EventResult {
	if event.Kind == gfx.PointerDown && s.OnActivate != nil {
		s.OnActivate()
	}
	if result := s.code.Pointer(event); result.Handled {
		return result
	}
	if event.Kind != gfx.PointerDown || s.snapshot.ReadOnly {
		return gfx.EventResult{}
	}
	if _, composing := s.buffer.Composition(); composing {
		return gfx.EventResult{}
	}
	part, ok := event.Target.In(s.canvas.Parts())
	if event.Button != gfx.PointerButtonPrimary && !(event.Button == gfx.PointerButtonSecondary && ok && part == breakpointPart && s.OnEditBreakpoint != nil) {
		return gfx.EventResult{}
	}
	if !ok {
		s.DismissCompletion()
		return gfx.EventResult{}
	}
	switch {
	case part >= firstCompletionPart && !isFoldPart(part):
		s.acceptCompletion((part - firstCompletionPart) / 2)
		return gfx.EventResult{Handled: true, Repaint: true}
	case part == breakpointPart:
		value := s.buffer.String()
		if offset, ok := s.code.OffsetAtY(event.Y - s.gutter.Y + s.code.ScrollY()); ok {
			line := 1 + strings.Count(value[:offset], "\n")
			if event.Button == gfx.PointerButtonSecondary {
				s.OnEditBreakpoint(line)
			} else {
				s.toggleBreakpoint(line)
			}
			return gfx.EventResult{Handled: true, Repaint: true}
		}
	case isFoldPart(part):
		s.toggleFold((part - firstFoldPart) / 2)
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

func (s *Editor) toggleFold(header int) {
	s.syncDebug()
	fold, ok := s.folds.RangeForHeader(header)
	if !ok {
		return
	}
	inside := func(line int) bool { return line > fold.Header && line <= fold.LastLine }
	if !s.folds.IsCollapsed(header) && inside(s.debug.execution-1) {
		return // never hide the current paused location
	}
	s.folds.Toggle(header)
	if s.folds.IsCollapsed(header) && inside(s.caretLine()-1) {
		value := s.buffer.String()
		end := text.OffsetAt(value, text.Position{Line: header})
		end += strings.IndexByte(value[end:], '\n') // a fold has at least one following line
		s.buffer.MoveTo(s.buffer.RuneIndex(end), false)
	}
}
