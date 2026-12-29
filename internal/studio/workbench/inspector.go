package workbench

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/settings"
	"motty/internal/workbench/icons"
)

// The inspector yields its width before the editor or project panel does.
// Resizing temporarily hides it, without overwriting the user's preference.
const inspectorMinWidth = 1150

func (w *Workbench) inspectorID() string {
	if ui.PageBounds().Width < inspectorMinWidth {
		return ""
	}
	switch w.layout.Inspector {
	case "hidden":
		return ""
	case "go":
		return "go"
	}
	return "structure"
}

type declaration struct {
	kind, name   string
	line, offset int
}

type structureState struct {
	id       int
	revision uint64
	path     string
	items    []declaration
	job      windowJob[[]declaration]
	list     ui.ListState
}

func declarations(ctx context.Context, value string) []declaration {
	files := token.NewFileSet()
	f, _ := parser.ParseFile(files, "", value, parser.SkipObjectResolution)
	if f == nil {
		return nil
	}
	var out []declaration
	add := func(kind, name string, id *ast.Ident) {
		if id == nil || id.Name == "_" {
			return
		}
		pos := files.PositionFor(id.Pos(), false)
		out = append(out, declaration{kind, name, pos.Line, pos.Offset})
	}
	for _, node := range f.Decls {
		if ctx.Err() != nil {
			return nil
		}
		switch d := node.(type) {
		case *ast.FuncDecl:
			if d.Name != nil {
				kind := "func"
				if d.Recv != nil {
					kind = "method"
				}
				add(kind, d.Name.Name+"()", d.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch v := spec.(type) {
				case *ast.TypeSpec:
					kind := "type"
					switch v.Type.(type) {
					case *ast.StructType:
						kind = "struct"
					case *ast.InterfaceType:
						kind = "interface"
					}
					add(kind, v.Name.Name, v.Name)
				case *ast.ValueSpec:
					for _, id := range v.Names {
						add(d.Tok.String(), id.Name, id)
					}
				}
			}
		}
	}
	return out
}

func (w *Workbench) updateStructure() {
	s := &w.structure
	if w.inspectorID() != "structure" {
		s.job.stop()
		s.id = 0
		s.items = nil
		return
	}
	if w.doc.Composing() {
		return
	}
	rev := w.doc.Revision()
	if s.id == w.docID && s.revision == rev && s.path == w.doc.Path() {
		return
	}
	s.job.stop()
	s.id, s.revision, s.path = w.docID, rev, w.doc.Path()
	s.items = nil
	if !w.doc.IsGo() || len(w.doc.Text()) > 1<<20 || w.files.wake == nil {
		return
	}
	value := w.doc.Text()
	startWindowJob(&s.job, w.files.wake, func(ctx context.Context) []declaration { return declarations(ctx, value) })
}

func (w *Workbench) inspectorView(id string) {
	t := ui.PageTheme()
	title := "Structure"
	icon := icons.ListTree
	if id == "go" {
		title = "Go tools"
		icon = icons.MitGo
	}
	ui.Key("inspector")
	ui.Column().Width(min(310, ui.PageBounds().Width*.19)).Shrink(0).MarginLeft(6).Background(t.Card).Radius(8).Clip().Children(func() {
		ui.Row().Height(35).PadX(10).Gap(7).Items(ui.Center).Children(func() {
			ui.Icon(icon).Size(16, 16).Color(accent())
			ui.Text(title).FontSize(13).Bold().Grow(1)
			if toolIconButton("Hide inspector", icons.Minus, false) {
				w.layout.Inspector = "hidden"
			}
		})
		line()
		if id == "go" {
			w.goInspector()
			return
		}
		s := &w.structure
		ui.Row().Height(34).PadX(12).Gap(6).Items(ui.Center).Children(func() {
			icon, ink := fileGlyph(w.doc.Name())
			ui.Icon(icon).Size(17, 17).Color(ink)
			ui.Text(w.doc.Name()).FontSize(12).Grow(1).Ellipsis()
			ui.Text(fmt.Sprint(len(s.items))).FontSize(11).Muted()
		})
		if len(s.items) == 0 {
			label := "No declarations"
			if !w.doc.IsGo() {
				label = "Open a Go file to see its structure"
			} else if len(w.doc.Text()) > 1<<20 {
				label = "Structure paused above 1 MiB"
			} else if s.job.done != nil {
				label = "Reading declarations…"
			}
			ui.Column().Pad(14).Children(func() { ui.Text(label).FontSize(12).Muted() })
			return
		}
		ui.List(&s.list, len(s.items), func(row ui.ListRow) {
			decl := s.items[row.Index]
			row.Element.Height(27).PadX(10).Gap(8).Items(ui.Center).Children(func() {
				ink := accent()
				switch decl.kind {
				case "func", "method":
					ink = t.Success
				case "var", "const":
					ink = t.WarningColor()
				}
				ui.Row().Size(17, 17).Radius(5).Background(ink.WithAlpha(.15)).Center().Children(func() { ui.Text(strings.ToUpper(decl.kind[:1])).Bold().FontSize(11).Color(ink) })
				if ui.Button(decl.name).XSmall().TextStart().Ghost().Grow(1).MinWidth(0).FontSize(12).Tooltip(decl.kind + " " + decl.name).Disabled(w.files.busy || w.doc.Composing()).Clicked() {
					source, ok := w.doc.SourceSnapshot()
					if ok && s.id == w.docID && s.revision == w.doc.Revision() {
						ui.After(func() {
							if w.doc.RevealSource(source, decl.offset) {
								w.focusNext = editorPane
							}
						})
					}
				}
				ui.Text(fmt.Sprint(decl.line)).FontSize(11).Muted()
			})
		}).Grow(1).Basis(0).Scrollbars().Label("Go declarations")
	})
}

func (w *Workbench) goInspector() {
	ui.Scroll().Grow(1).FillWidth().Children(func() {
		ui.Column().Pad(12).Gap(9).FillWidth().Children(func() {
			for _, id := range settings.GoTools {
				tool := w.discovery.result.Tools[id]
				ui.Row().Gap(6).Height(22).Items(ui.Center).Children(func() {
					icon := icons.MitGo
					if id == "dlv" {
						icon = icons.Bug
					}
					ui.Icon(icon).Size(16, 16).Color(accent())
					ui.Text(id).FontSize(13).Bold().Grow(1)
					ui.Text(tool.Source).FontSize(11).Muted()
				})
				label := tool.Version
				if label == "" {
					label = tool.Problem
				}
				if label == "" {
					label = "Not checked"
				}
				ui.Text(label).FontSize(12).Muted().Ellipsis().EllipsisTooltip(true)
				if tool.Path != "" {
					ui.Text(tool.Path).FontSize(11).Ellipsis().EllipsisTooltip(true)
				}
				line()
			}
			if w.folder.current == nil || !w.folder.current.Trusted() {
				ui.Paragraph("Trust a project to check versions and start tools.", 3).FontSize(12).Muted()
			}
			if w.discovery.notice != "" {
				ui.Text(w.discovery.notice).FontSize(12).Ellipsis().EllipsisTooltip(true)
			}
			if ui.Button("Configure Go tools").Icon(icons.Settings).Small().Outline().Disabled(w.files.busy).Clicked() {
				w.openGoSettings()
			}
			if ui.Button("Detect & restart").Small().Icon(icons.RotateCw).Disabled(w.folder.current == nil || !w.folder.current.Trusted() || w.files.busy || w.debug.cancel != nil).Clicked() {
				ui.After(w.detectTools)
			}
		})
	})
}
