package workbench

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/codeeditor"
	"github.com/vivaui/viva/window"
	"motty/internal/localshell"
	"motty/internal/term"
	"motty/internal/termsize"
	"motty/internal/workbench/icons"
)

type terminals struct {
	tabs   []*console
	active *console
	next   int
	focus  bool
	id     gfx.ID
}

type shellResult struct {
	shell *localshell.Shell
	err   error
}

type console struct {
	id             int
	name           string
	ready          chan shellResult
	stop           chan struct{}
	shell          *localshell.Shell
	screen         *term.Terminal
	canvas         codeeditor.Canvas
	input          window.TextInput
	status         string
	exited         bool
	bounds         gfx.Rect
	font, cw, ch   float32
	anchor, end    term.Position
	drag, selected bool
}

func (w *Workbench) terminalFocused() bool {
	return w.active.id == "terminal" && !w.layout.ToolsHidden && w.consoles.active != nil && ui.Canvas().Focused() == w.consoles.id
}

func (w *Workbench) showTerminal() {
	w.active = toolWithID("terminal")
	w.layout.ToolsHidden = false
	w.consoles.focus = true
	w.focusNext = 0
}

func (w *Workbench) newConsole(kind, dir string) {
	s := w.folder.current
	if s == nil || !s.Trusted() || w.files.busy {
		w.files.status = "Trust the project before starting a terminal"
		return
	}
	p := &w.consoles
	p.next++
	c := &console{id: p.next, name: fmt.Sprintf("%s %d", kind, p.next), font: 14, screen: term.New(80, 24, 5000), ready: make(chan shellResult, 1), stop: make(chan struct{}), status: "Starting…"}
	wake := w.files.wake
	if !s.StartTool(func(ctx context.Context) {
		root := s.Root()
		pin, err := root.Pin(dir)
		var shell *localshell.Shell
		if err == nil {
			pin.Close()
			cfg := localshell.Config{Dir: filepath.Join(root.Path(), dir), Cols: 80, Rows: 24, Notify: wake}
			if runtime.GOOS == "windows" {
				system := filepath.Join(os.Getenv("SYSTEMROOT"), "System32")
				cfg.Shell = filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
				if kind == "CMD" {
					cfg.Shell = filepath.Join(system, "cmd.exe")
				}
				if !filepath.IsAbs(cfg.Shell) {
					err = fmt.Errorf("missing Windows system directory")
				}
			}
			if err == nil && ctx.Err() == nil {
				shell, err = localshell.Start(cfg)
			}
		}
		c.ready <- shellResult{shell, err}
		wake()
		if shell == nil {
			return
		}
		select {
		case <-ctx.Done():
		case <-c.stop:
		case <-shell.Done():
		}
		shell.Close()
		<-shell.Done()
		wake()
	}) {
		return
	}
	c.initCanvas()
	p.tabs = append(p.tabs, c)
	p.active = c
	w.showTerminal()
}

func (w *Workbench) wakeConsoles() {
	for _, c := range w.consoles.tabs {
		if c.shell == nil {
			select {
			case result := <-c.ready:
				if result.err != nil {
					c.status = result.err.Error()
					c.exited = true
					continue
				}
				c.shell = result.shell
				if c.shell == nil {
					continue
				}
				c.status = ""
				c.screen.SetIsolatedScreenReflow(c.shell.IsolatedScreenReflow())
				c.screen.SetReply(func(b []byte) { c.shell.Write(b) })
				cols, rows := c.screen.Size()
				c.shell.Resize(termsize.Size{Cols: cols, Rows: rows})
			default:
				continue
			}
		}
		if !c.exited {
			c.screen.Write(c.shell.Drain(nil))
			select {
			case <-c.shell.Done():
				c.screen.Write(c.shell.Drain(nil))
				c.exited = true
				c.status = fmt.Sprintf("Exited (%d)", c.shell.ExitStatus())
			default:
			}
		}
	}
}

func (c *console) send(b []byte) bool {
	if c.shell == nil || c.exited || len(b) == 0 {
		return false
	}
	c.selected = false
	c.screen.ScrollToBottom()
	if !c.shell.Write(b) {
		c.status = "Input queue full"
		return false
	}
	return true
}

func (c *console) copy() {
	if c.selected {
		app.SetClipboardText(c.screen.SelectedText(c.anchor, c.end))
		c.selected = false
	}
}

func (c *console) paste() {
	if value, err := app.ClipboardText(); err == nil {
		c.send(term.EncodePaste(value, c.screen.Modes().BracketedPaste))
	}
}

func (c *console) initCanvas() {
	c.input.OnEvent = func(e window.TextEvent) (window.TextState, error) {
		var state window.TextState
		switch e.Kind {
		case window.TextSetMarked:
			state = window.TextState{Value: e.Text, Selection: e.MarkedSelection, Composition: window.TextRange{End: utf8.RuneCountInString(e.Text)}, Composing: e.Text != ""}
		case window.TextInsert:
			c.send([]byte(e.Text))
		case window.TextPaste:
			c.send(term.EncodePaste(e.Text, c.screen.Modes().BracketedPaste))
		}
		c.input.State = state
		return state, nil
	}
	c.canvas = codeeditor.Canvas{Role: gfx.RoleTerminal, Draw: c.draw, Text: func(window.TextInputContext) *window.TextInput {
		if c.shell == nil || c.exited {
			return nil
		}
		c.input.KeyReleases = c.screen.Modes().Win32Input || c.screen.KeyboardFlags() != 0
		return &c.input
	}, Key: c.key, Pointer: c.pointer, Scroll: func(e gfx.ScrollEvent) gfx.EventResult {
		if e.DeltaY != 0 {
			step := 3
			if e.DeltaY > 0 {
				step = -3
			}
			c.screen.Scroll(step)
			c.selected = false
		}
		return gfx.EventResult{Handled: true, Repaint: true}
	}}
}

func (c *console) key(e gfx.KeyEvent) gfx.EventResult {
	ok := gfx.EventResult{Handled: true, Repaint: true}
	if !e.Release && e.Modifiers&gfx.ModifierControl != 0 {
		switch strings.ToLower(e.Text) {
		case "c":
			if c.selected {
				c.copy()
				return ok
			}
		case "v":
			c.paste()
			return ok
		}
	}
	m := c.screen.Modes()
	var data []byte
	if m.Win32Input {
		data = term.EncodeWin32Key(e)
	}
	if len(data) == 0 {
		data = term.EncodeKeyEventWithModifyOtherKeys(e, c.screen.KeyboardFlags(), c.screen.ModifyOtherKeys(), m.AppCursorKeys, term.DeleteByte)
	}
	if c.send(data) {
		return ok
	}
	return gfx.EventResult{}
}

func (c *console) pointer(e gfx.PointerEvent) gfx.EventResult {
	if c.cw <= 0 || c.ch <= 0 {
		return gfx.EventResult{}
	}
	cols, rows := c.screen.Size()
	pos := term.Position{Row: max(0, min(rows-1, int((e.Y-c.bounds.Y)/c.ch))), Column: max(0, min(cols-1, int((e.X-c.bounds.X)/c.cw)))}
	switch e.Kind {
	case gfx.PointerDown:
		c.drag = true
		c.selected = false
		c.anchor = pos
		c.end = pos
	case gfx.PointerMove, gfx.PointerUp:
		if !c.drag {
			return gfx.EventResult{}
		}
		c.end = pos
		c.selected = pos != c.anchor
		c.drag = e.Kind != gfx.PointerUp
	default:
		c.drag = false
	}
	return gfx.EventResult{Repaint: true}
}

func (c *console) draw(d *ui.DrawContext) {
	canvas := d.Canvas
	c.bounds = d.Rect
	c.cw, c.ch = canvas.CellSize(c.font)
	if c.cw <= 0 || c.ch <= 0 {
		return
	}
	cols, rows := max(2, int(d.Rect.Width/c.cw)), max(1, int(d.Rect.Height/c.ch))
	if x, y := c.screen.Size(); x != cols || y != rows {
		c.screen.Resize(cols, rows)
		if c.shell != nil && !c.exited {
			c.shell.Resize(termsize.Size{Cols: cols, Rows: rows})
		}
	}
	canvas.Clip(d.Rect)
	defer canvas.Unclip()
	canvas.Fill(d.Rect, d.Theme.Background)
	a, b := c.anchor, c.end
	if a.Row*cols+a.Column > b.Row*cols+b.Column {
		a, b = b, a
	}
	for i := 0; i < rows; i++ {
		r := gfx.Rect{X: d.Rect.X, Y: d.Rect.Y + float32(i)*c.ch, Width: d.Rect.Width, Height: c.ch}
		if c.selected && i >= a.Row && i <= b.Row {
			l, h := 0, cols
			if i == a.Row {
				l = a.Column
			}
			if i == b.Row {
				h = b.Column + 1
			}
			canvas.Fill(gfx.Rect{X: r.X + float32(l)*c.cw, Y: r.Y, Width: float32(h-l) * c.cw, Height: c.ch}, d.Theme.Muted)
		}
		canvas.Label(c.screen.RowText(i), r, gfx.TextStyle{Mono: true, Size: c.font, Color: d.Theme.Foreground})
	}
	cur := c.screen.Cursor()
	c.input.FontSize = c.font
	c.input.Color = d.Theme.Foreground
	c.input.Bounds = gfx.Rect{X: d.Rect.X + float32(cur.X)*c.cw, Y: d.Rect.Y + float32(cur.Y)*c.ch, Width: c.cw, Height: c.ch}
	if cur.Visible && canvas.Focused() == d.Node.ID {
		r := c.input.Bounds
		r.Width = 2
		canvas.Fill(r, d.Theme.Primary)
	}
}

func (w *Workbench) terminalView() {
	p := &w.consoles
	trusted := w.folder.current != nil && w.folder.current.Trusted() && !w.files.busy
	ui.Row().Height(34).PadX(8).Items(ui.Center).Gap(4).Children(func() {
		kinds := []string{"PowerShell", "CMD"}
		if runtime.GOOS != "windows" {
			kinds = []string{"Shell"}
		}
		for _, kind := range kinds {
			if ui.Button("+ " + kind).Icon(icons.SquareTerminal).Small().Ghost().Disabled(!trusted).Clicked() {
				ui.After(func() { w.newConsole(kind, ".") })
			}
		}
		ui.Scroll().Sideways().Grow(1).MinWidth(0).Height(30).Children(func() {
			ui.Row().Children(func() {
				for _, c := range p.tabs {
					ui.KeyInt(c.id)
					if ui.Button(c.name).Small().Outline().Disabled(p.active == c).Clicked() {
						p.active = c
						p.focus = true
					}
				}
			})
		})
		if c := p.active; c != nil {
			for _, a := range []struct {
				label string
				icon  gfx.Icon
			}{{"Copy", icons.Copy}, {"Paste", icons.ClipboardPaste}, {"A−", icons.Minus}, {"A+", icons.Plus}, {"Close", icons.X}} {
				action := a.label
				if toolIconButton("Terminal "+action, a.icon, false) {
					p.focus = true
					switch action {
					case "Copy":
						c.copy()
					case "Paste":
						c.paste()
					case "A−":
						c.font = max(9, c.font-1)
					case "A+":
						c.font = min(32, c.font+1)
					case "Close":
						close(c.stop)
						p.tabs = slices.DeleteFunc(p.tabs, func(x *console) bool { return x == c })
						p.active = nil
						if len(p.tabs) > 0 {
							p.active = p.tabs[len(p.tabs)-1]
						}
					}
				}
			}
		}
	})
	c := p.active
	if c == nil {
		label := "Create a terminal in the project folder."
		if !trusted {
			label = "Open and trust a project to start a terminal."
		}
		ui.Row().Grow(1).Center().Gap(10).Children(func() {
			ui.Icon(icons.SquareTerminal).Size(20, 20).Color(ui.PageTheme().MutedForeground)
			ui.Text(label).FontSize(13).Muted()
			if w.folder.current != nil && !trusted && ui.Button("Trust project…").Icon(icons.Shield).Small().Outline().Disabled(w.files.busy).Clicked() {
				w.folder.trustPrompt = true
			}
		})
		return
	}
	if c.status != "" {
		ui.Text(c.status).FontSize(11).Ellipsis().EllipsisTooltip(true)
	}
	ui.KeyInt(c.id)
	box := codeeditor.CanvasView("Terminal input", &c.canvas).Grow(1).FillWidth()
	p.id = box.N().ID
	if p.focus {
		box.RequestFocus()
		p.focus = false
	}
}
