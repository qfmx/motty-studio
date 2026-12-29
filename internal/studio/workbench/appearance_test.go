//go:build darwin || windows || linux

package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
)

// Optional native-rendered snapshots, with no visible window, user files or
// external tools. Use a fresh output folder to keep runs independent.
func TestST028Appearance(t *testing.T) {
	out := os.Getenv("STUDIO_TEST_SCREENSHOTS")
	if out == "" {
		t.Skip("set STUDIO_TEST_SCREENSHOTS to an output directory")
	}
	root := filepath.Join(docDir(t), "studio-demo")
	for _, dir := range []string{"cmd", "internal", "pkg", "assets"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"go.mod": "module example.invalid/demo\n", "README.md": "# Studio Demo\n", "config.yaml": "port: 8080\n", ".gitignore": "build/\n", "server.go": `package main

import (
"fmt"
"net/http"
"time"
)

// Server holds the configuration of the local development server.
type Server struct {
    Port    int
    Timeout time.Duration
}

func NewServer(port int) *Server {
    return &Server{Port: port, Timeout: 5 * time.Second}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    fmt.Fprintf(w, "Hello from %s!", r.URL.Path)
}

func main() {
    server := NewServer(8080)
    http.ListenAndServe(":8080", server)
}
`} {
		writeFile(t, filepath.Join(root, name), body)
	}
	invalidator := new(app.Invalidator)
	w := New(DefaultLayout(), invalidator.Invalidate)
	defer w.ShutdownProject()
	page := ui.NewPage(ui.PageConfig{View: w.View, Theme: w.Theme()})
	cfg := desktop.Configure(page, app.Config{Title: "Motty Studio Dev", WindowMode: app.WindowCustomTitlebar, TitlebarHeight: TitlebarHeight, WindowControls: func() app.WindowControlsStyle { return app.WindowControlsStyle{Foreground: w.Theme().Foreground} }, Width: 1440, Height: 900, Invalidator: invalidator, OnWake: w.Wake})
	s, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	shot := func(name string) {
		t.Helper()
		if err := s.Advance(300 * time.Millisecond); err != nil {
			t.Fatal(err)
		}
		for _, p := range headless.CheckLayout(s.Snapshot()) {
			t.Logf("%s: %s %q %s", name, p.Kind, p.Text, p.Detail)
		}
		if err := s.Screenshot(filepath.Join(out, name+".png")); err != nil {
			t.Fatal(err)
		}
	}
	pumpUntil(t, d, func() bool { return w.structure.job.done == nil })
	shot("welcome")
	if err := d.Resize(1080, 680); err != nil {
		t.Fatal(err)
	}
	shot("laptop")
	if err := d.Resize(1440, 900); err != nil {
		t.Fatal(err)
	}
	pickFolder(t, w, d, "Open Folder", root)
	waitTree(t, w, d)
	pumpUntil(t, d, func() bool { return w.structure.job.done == nil })
	shot("project-open")
	for _, name := range []string{"go.mod", "README.md", "server.go"} {
		openPointFile(t, w, d, filepath.Join(root, name))
	}
	pumpUntil(t, d, func() bool { return w.structure.job.done == nil })
	shot("workbench")
	if err := d.Resize(1918, 1038); err != nil {
		t.Fatal(err)
	}
	shot("wide")
	if err := d.Resize(1440, 900); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Terminal")
	shot("terminal")
	click(t, d, "Run")
	click(t, d, "Toggle Go tools")
	shot("go-tools")
	click(t, d, "Toggle Structure")
	w.prefs.theme = ui.LightTheme()
	w.files.wake()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, d, func() bool { return w.structure.job.done == nil })
	shot("light")
	w.RefreshTheme()
	w.files.wake()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Switch projects")
	shot("projects")
	if err := d.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	click(t, d, "File")
	shot("file-menu")
	if err := d.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	shortcut(t, d, '\\')
	shot("split")
	if err := d.Resize(MinWidth, MinHeight); err != nil {
		t.Fatal(err)
	}
	shot("compact")
}

func TestST028StudioChrome(t *testing.T) {
	w, d := openWorkbench(t, DefaultLayout())
	t.Cleanup(w.ShutdownProject)
	if w.Theme().Background.Red >= .5 {
		t.Fatal("fresh profile must start with Studio dark theme")
	}
	if err := d.Resize(1440, 900); err != nil {
		t.Fatal(err)
	}
	pumpUntil(t, d, func() bool { return w.structure.job.done == nil })
	requireHit(t, d, "greet()")
	click(t, d, "greet()")
	if w.doc.Position().Caret != strings.Index(w.doc.Text(), "greet(name") {
		t.Fatal("outline did not navigate", w.doc.Position())
	}
	assertFocus(t, d, "Go source")
	click(t, d, "Toggle Go tools")
	requireHit(t, d, "Configure Go tools")
	if !requireHit(t, d, "Detect & restart").Disabled {
		t.Fatal("tools enabled without trust")
	}
	click(t, d, "Toggle Go tools")
	if _, ok := hit(d, "Configure Go tools"); ok {
		t.Fatal("inspector did not collapse")
	}
	click(t, d, "Edit menu")
	click(t, d, "Find")
	requireHit(t, d, "Find text")
	click(t, d, "Close find")
	click(t, d, "Switch projects")
	requireHit(t, d, "Open Folder…")
	if err := d.Key(gfx.KeyEscape, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Resize(MinWidth, MinHeight); err != nil {
		t.Fatal(err)
	}
	if _, ok := hit(d, "Toggle Structure"); ok {
		t.Fatal("inspector must yield to editor")
	}
	for _, label := range []string{"File", "Settings", "Tab Actions", "Terminal", "Go source", "Hide Tools"} {
		b := requireHit(t, d, label).Bounds
		if b.X < 0 || b.X+b.Width > MinWidth || b.Y+b.Height > MinHeight {
			t.Fatal(label, b)
		}
	}
}
