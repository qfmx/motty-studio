// Package editor connects Studio's text buffer to Viva's code editor view.
package editor

import (
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"
)

const sampleGo = `package main

import "fmt"

// greet returns a greeting for the given name.
func greet(name string) string {
	return "你好，" + name
}

func main() {
	fmt.Println(greet("Studio"))
}
`

// View adds the editor header and the actual text control to the current page.
// A focus request goes to the text control, not the pane surrounding it.
func (s *Editor) View(focus, busy bool) {
	theme := ui.PageTheme()
	s.colors = editorColors(theme)
	s.snapshot.ReadOnly = busy
	ui.Row().Height(38).PadX(12).Gap(8).Items(ui.Center).Background(theme.Card).Children(func() {
		name := s.Path()
		if name == "" {
			name = s.name
		}
		if s.Dirty() {
			name += " *"
		}
		ui.Text(name).FontSize(12).MinWidth(0).Ellipsis().EllipsisTooltip(true)
		if s.Base().ReadOnly() {
			ui.Text("Read-only on disk").FontSize(11).Muted()
		}
		if s.IsGo() && s.Large() {
			ui.Text("Large file · syntax and LSP paused").FontSize(11).Muted().Ellipsis().EllipsisTooltip(true)
		} else if s.Path() == "" {
			ui.Text("Not saved to disk").FontSize(11).Muted()
		}
		ui.Spacer().Grow(1)
		if ui.Button("A−").Small().Ghost().Tooltip("Decrease editor font size").Disabled(s.snapshot.FontSize <= minFontSize).Clicked() {
			s.zoom(-2)
			focus = true
		}
		if ui.Button("A+").Small().Ghost().Tooltip("Increase editor font size").Disabled(s.snapshot.FontSize >= maxFontSize).Clicked() {
			s.zoom(2)
			focus = true
		}
		if ui.Button("Undo").Small().Ghost().Disabled(busy || !s.buffer.CanUndo()).Clicked() {
			s.buffer.Undo()
			s.sourceChanged()
			focus = true
		}
		if ui.Button("Redo").Small().Ghost().Disabled(busy || !s.buffer.CanRedo()).Clicked() {
			s.buffer.Redo()
			s.sourceChanged()
			focus = true
		}
	})
	ui.Row().Height(1).Background(theme.Border)
	ui.Key("source")
	label := "Document text"
	if s.snapshot.Language == "go" {
		label = "Go source"
	}
	box := codeeditor.CanvasView(label, &s.canvas).Grow(1).FillWidth()
	// The page wrapper adds a generic hit before CodeEditor paints its own.
	// Leave that wrapper presentational so Viva's text service uses the editor
	// hit with its multiline geometry, pointer placement and IME caret anchor.
	box.HitWith(box.N().ID, label, gfx.HitOptions{Role: gfx.RoleGroup, Presentational: true})
	if s.OnActivate != nil && busy && ui.Canvas().Focused() == box.N().ID {
		ui.After(s.OnActivate)
	}
	if !busy && s.IsGo() {
		space := box.Shortcut(gfx.ModifierControl, " ")
		alternate := box.Shortcut(gfx.ModifierAlt, "/")
		if (space || alternate) && ui.Canvas().Focused() == box.N().ID {
			s.completeGo()
		}
	}
	if focus && !busy {
		box.RequestFocus()
	}
}

func (s *Editor) key(event gfx.KeyEvent) gfx.EventResult {
	if event.Release || s.active != s || s.snapshot.ReadOnly {
		return gfx.EventResult{}
	}
	if _, composing := s.buffer.Composition(); composing {
		// The native input method owns navigation and commands during preedit.
		return gfx.EventResult{}
	}
	if part, ok := event.Target.In(s.canvas.Parts()); ok {
		if isFoldPart(part) && event.Modifiers == 0 && (event.Key == gfx.KeyEnter || event.Key == gfx.KeySpace) {
			s.toggleFold((part - firstFoldPart) / 2)
			return gfx.EventResult{Handled: true, Repaint: true}
		}
		return gfx.EventResult{} // no editing commands on gutter or scrollbar hits
	}
	if s.OnFindKey != nil && s.OnFindKey(event) {
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if s.completionKey(event) {
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if !event.Repeat && s.OnDebugKey != nil && s.OnDebugKey(event) {
		s.DismissCompletion()
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if event.Key == gfx.KeyF12 && event.Modifiers == 0 && !event.Repeat && s.OnDefinition != nil {
		if cursor, ok := s.CursorSnapshot(); ok {
			s.DismissCompletion()
			s.OnDefinition(cursor)
			return gfx.EventResult{Handled: true, Repaint: true}
		}
	}
	if event.Key == gfx.KeyF8 && event.Modifiers == ui.Primary && !event.Repeat {
		s.toggleBreakpoint(s.caretLine())
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if cmd, ok := components.CodeEditorCommandForKey(event); ok && cmd.Apply(s.buffer) {
		s.sourceChanged()
		s.code.Reveal(s.buffer.ByteOffset(s.buffer.Caret()))
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	if movement, extend := components.TextareaMovementForKey(event.Key, event.Modifiers); movement != components.TextareaMoveNone {
		value := s.buffer.String()
		offset := s.code.Move(value, s.buffer.ByteOffset(s.buffer.Caret()), movement)
		s.buffer.MoveTo(s.buffer.RuneIndex(offset), extend)
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}
