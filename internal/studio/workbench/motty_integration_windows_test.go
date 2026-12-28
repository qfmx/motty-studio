package workbench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"motty/internal/studio/dap"
	"motty/internal/studio/delve"
	"motty/internal/studio/editor"
	"motty/internal/studio/languages/golang"
	"motty/internal/studio/lsp"
)

// Export the two local indexes, not working directories containing profiles,
// untracked secrets or build outputs. Only the disposable copy is edited.
func copyReviewWorkspace(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"motty", "viva"} {
		from := filepath.Join("..", "..", "..", "..", name)
		if name == "motty" {
			from = filepath.Join("..", "..", "..")
		}
		prefix := filepath.ToSlash(filepath.Join(root, name)) + "/"
		cmd := exec.CommandContext(t.Context(), "git", "-C", from, "checkout-index", "--all", "--prefix="+prefix)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("export %s: %s (%v)", name, out, err)
		}
	}
	return root
}

func reviewTools(t *testing.T, root string) (lsp.Config, delve.Config) {
	t.Helper()
	dlv := testedDelve(t)
	gopls := os.Getenv("STUDIO_TEST_GOPLS")
	if !filepath.IsAbs(gopls) {
		t.Fatal("set STUDIO_TEST_GOPLS to an absolute path")
	}
	if out, err := exec.CommandContext(t.Context(), gopls, "version").Output(); err != nil || strings.TrimSpace(string(out)) != "golang.org/x/tools/gopls "+golang.TestedVersion {
		t.Fatalf("need gopls %s: %s (%v)", golang.TestedVersion, out, err)
	}
	project := filepath.Join(root, "motty")
	debug, err := delve.NewProject(dlv, filepath.Join(project, "cmd", "motty"), project)
	if err != nil {
		t.Fatal(err)
	}
	profile := t.TempDir()
	home := filepath.Join(profile, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, "st014.txt"), "Studio review - ST-014\n")
	tags, err := golang.BuildTags("dev,vivahead")
	if err != nil {
		t.Fatal(err)
	}
	env := []string{tags, "GOENV=off", "GOWORK=off", "HOME=" + home, "USERPROFILE=" + home, "APPDATA=" + profile, "LOCALAPPDATA=" + profile}
	for _, key := range []string{"GOCACHE", "GOMODCACHE"} {
		out, err := exec.CommandContext(t.Context(), "go", "env", key).Output()
		if err != nil {
			t.Fatal(err)
		}
		env = append(env, key+"="+strings.TrimSpace(string(out)))
	}
	lang := golang.Config(gopls, project)
	lang.DefinitionRoots = []string{filepath.Join(root, "viva")}
	lang.Env = append(lang.Env, env...)
	debug.Env = append(env, "MOTTY_DATA_DIR="+filepath.Join(profile, "data"), "MOTTY_LANG=en", "VIVA_HEADLESS=1", "VIVA_HEADLESS_SCALE=1")
	debug.Args = []string{"--local-shell=" + filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"), "--dir=" + home}
	debug.StdinFrom = filepath.Join(profile, "review.txt")
	writeFile(t, debug.StdinFrom, `resize 1400 900
settle 300
click "Files: browse this computer"
waitfor st014.txt 10000
click st014.txt
click id:sftp/sftp-open-entry
settle 500
windows
quit
`)
	return lang, debug
}

func reviewCompletion(t *testing.T, w *Workbench, d *app.Driver, service *lsp.Service, name, prefix string) {
	t.Helper()
	original := w.doc.Text()
	start := strings.Index(original, name)
	if start < 0 {
		t.Fatal("missing cross-package call")
	}
	caret := start + len(prefix)
	source, _ := w.doc.SourceSnapshot()
	w.doc.RevealSource(source, caret)
	pos := utf8.RuneCountInString(original[:caret])
	if err := d.SelectText(pos, pos+len(name)-len(prefix)); err != nil {
		t.Fatal(err)
	}
	if err := d.Key(gfx.KeyBackspace, 0); err != nil {
		t.Fatal(err)
	}
	if !w.doc.Dirty() || !strings.Contains(w.doc.Text(), prefix+"(") {
		t.Fatal("expected an unsaved partial selector")
	}
	cold := benchNow()
	deadline := time.After(2 * time.Minute)
	for {
		if err := d.Pump(); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(w.doc.Problems(), func(p editor.Problem) bool { return strings.Contains(p.Message, prefix) }) {
			break
		}
		select {
		case <-d.Wakes():
		case <-deadline:
			t.Fatalf("missing unsaved diagnostic: %v, %v", service.Status(), w.doc.Problems())
		}
	}
	t.Logf("unsaved selector to first diagnostic: %v", benchNow()-cold)
	source, _ = w.doc.SourceSnapshot()
	var rpc, visible timings
	for i := 0; i <= 100; i++ {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		start := benchNow()
		_, err := golang.At(ctx, service, w.documentID(source), source.Value, caret, "textDocument/completion")
		elapsed := benchNow() - start
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		start = benchNow()
		if err := d.Key(gfx.KeySpace, gfx.ModifierControl); err != nil {
			t.Fatal(err)
		}
		waitLanguage(t, d, "semantic completion", func() bool {
			_, ok := hit(d, name)
			return ok && w.language.completionDoc == w.documentID(source)
		}, service)
		if i > 0 {
			rpc = append(rpc, elapsed)
			visible = append(visible, benchNow()-start)
		}
		if i < 100 {
			if err := d.Key(gfx.KeyEscape, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, stat := range []struct {
		name string
		data timings
	}{{"RPC", rpc}, {"keys to list", visible}} {
		slices.Sort(stat.data)
		t.Logf("%s n=100 p50=%v p95=%v max=%v", stat.name, stat.data[49], stat.data[94], stat.data[99])
	}
	click(t, d, name)
	if w.doc.Text() != original {
		t.Fatal("completion did not restore the real source")
	}
	shortcut(t, d, 's')
	waitFile(t, w, d)
	if w.doc.Dirty() {
		t.Fatal(w.files.status)
	}
}

func TestST014SmallWorkspace(t *testing.T) {
	if os.Getenv("STUDIO_TEST_GOPLS") == "" {
		t.Skip("set STUDIO_TEST_GOPLS and STUDIO_TEST_DLV for the combined run")
	}
	w, d := openDelveFixture(t, testedDelve(t))
	cfg := golang.Config(os.Getenv("STUDIO_TEST_GOPLS"), w.debug.config.Dir)
	cfg.Env = append(cfg.Env, "GOENV=off", "GOWORK=off")
	cfg.Wake = w.files.wake
	s, err := lsp.Start(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	w.AttachLanguage(s)
	reviewCompletion(t, w, d, s, "Println", "Printl")
	breakAt(t, w, d, "result :=")
	click(t, d, "Debug")
	click(t, d, "Start Debugging")
	p := waitInspection(t, w, d)
	local(t, p, "a", "2")
	local(t, p, "b", "3")
	click(t, d, "Step Over")
	local(t, waitInspection(t, w, d), "result", "5")
	click(t, d, "Continue")
	waitDebug(t, w, d, "sum exit", func() bool { return w.debug.cancel == nil })
	if w.debug.state.Phase != dap.Ended || !w.debug.state.HasExitCode || w.debug.state.ExitCode != 0 || w.debug.inspection != nil || s.Status().Phase != "Ready" {
		t.Fatalf("combined run ended unexpectedly: %s (%+v)", w.debugStatus(), s.Status())
	}
}

func TestST014MottyWorkspace(t *testing.T) {
	if os.Getenv("STUDIO_TEST_MOTTY") != "1" {
		t.Skip("opt in to a local Motty + Viva index export and real gopls/Delve run")
	}
	root := copyReviewWorkspace(t)
	lang, debug := reviewTools(t, root)
	w, d := openWorkbench(t, DefaultLayout())
	w.ConfigureDelve(debug)
	t.Cleanup(w.CloseDebugger)
	lang.Wake = w.files.wake
	service, err := lsp.Start(t.Context(), lang)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	w.AttachLanguage(service)
	open := func(file string) {
		t.Helper()
		path := filepath.Join(debug.Root, file)
		w.OpenPath(path)
		waitFile(t, w, d)
		if !sameFilePath(path, w.doc.Path()) {
			t.Fatal(w.files.status)
		}
	}
	jump := func(symbol, expected string) {
		t.Helper()
		from := w.doc.Path()
		source, _ := w.doc.SourceSnapshot()
		index := strings.Index(source.Value, symbol+"(")
		if index < 0 || !w.doc.RevealSource(source, index+1) {
			t.Fatalf("cannot locate %s", symbol)
		}
		if err := d.Key(gfx.KeyF12, 0); err != nil {
			t.Fatal(err)
		}
		waitLanguage(t, d, "definition of "+symbol, func() bool {
			return w.language.definition.done == nil && !w.files.busy
		}, service)
		if sameFilePath(from, w.doc.Path()) || !sameFilePath(w.doc.Path(), filepath.Join(root, expected)) {
			t.Fatalf("F12 on %s: %s, %s (%+v)", symbol, w.doc.Path(), w.files.status, service.Status())
		}
		t.Logf("F12 %s: %s", symbol, expected)
	}
	open("cmd/motty/main.go")
	reviewCompletion(t, w, d, service, "ParseLocalTerminalLaunch", "ParseLocalTerminalL")
	jump("ParseLocalTerminalLaunch", "motty/internal/workbench/local_launch_args.go")
	open("cmd/motty/main.go")
	jump("RunApplication", "viva/app/application_native.go")
	open("internal/knownhosts/parse.go")
	jump("ParsePublicKey", "motty/third_party/golang.org/x/crypto/ssh/keys.go")
	open("internal/workbench/file_code.go")
	const statement = "m, code := d.owner.messages.FileWindow, d.owner.messages.CodeEditor"
	breakAt(t, w, d, statement)
	line := w.doc.Breakpoints()[0].Line
	click(t, d, "Debug")
	scratch := t.TempDir()
	t.Setenv("TEMP", scratch)
	t.Setenv("TMP", scratch)
	click(t, d, "Start Debugging")
	waitDebug(t, w, d, "Go build", func() bool {
		return slices.ContainsFunc(w.debug.state.Output, func(o dap.Output) bool { return strings.Contains(o.Text, "Building .") })
	})
	// The DAP progress message precedes exec. Wait for Go's private work
	// directory so cancellation also exercises the compiler's lifetime.
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(20 * time.Second)
	for {
		matches, err := filepath.Glob(filepath.Join(scratch, "motty-studio-dlv-*", "go-build*"))
		if err != nil || w.debug.state.Configured {
			t.Fatalf("missed the build cancellation window: %v", err)
		}
		if len(matches) != 0 {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("Go did not create a build directory")
		}
		if err := d.Pump(); err != nil {
			t.Fatal(err)
		}
	}
	tick.Stop()
	start := benchNow()
	click(t, d, "Stop")
	waitDebug(t, w, d, "build cancellation", func() bool { return w.debug.cancel == nil })
	t.Logf("cancel while configuring: %v (%s)", benchNow()-start, w.debugStatus())
	if w.debug.state.Phase != dap.Ended || w.debug.state.Configured || w.debug.inspection != nil || w.doc.ExecutionLine() != 0 {
		t.Fatalf("unclean cancellation: %s", w.debugStatus())
	}
	checkScratch := func() {
		t.Helper()
		entries, err := os.ReadDir(scratch)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "motty-studio-dlv-") {
				t.Fatal("debug binary or Go build directory not removed")
			}
		}
	}
	checkScratch()
	start = benchNow()
	click(t, d, "Start Debugging")
	waitDebug(t, w, d, "paintCodeEditor", func() bool {
		p := w.debug.inspection
		return p != nil && p.frame() != nil && p.scopeQuery.done == nil && len(p.pending) == 0
	})
	p := w.debug.inspection
	if !strings.HasSuffix(p.frame().Name, "paintCodeEditor") || w.doc.ExecutionLine() != line || w.debug.state.Stop.Reason != "breakpoint" || len(p.scopes) == 0 {
		t.Fatalf("wrong frame: %s, scopes=%d, line=%d", w.debugStatus(), len(p.scopes), line)
	}
	t.Logf("build to %s:%d %s: %v (%d frames)", w.doc.Name(), line, p.frame().Name, benchNow()-start, len(p.frames))
	breakAt(t, w, d, statement)
	waitDebug(t, w, d, "remove paint breakpoint", func() bool { return w.debug.canControl(dap.Continue) && len(w.debug.state.Breakpoints) == 0 })
	click(t, d, "Continue")
	waitDebug(t, w, d, "Motty exit", func() bool { return w.debug.cancel == nil })
	var output strings.Builder
	for _, out := range w.debug.state.Output {
		if out.Category == "stdout" {
			output.WriteString(out.Text)
		}
	}
	if !strings.Contains(output.String(), `title="File preview and editor"`) || strings.Contains(output.String(), "error ") || w.debug.state.Phase != dap.Ended || !w.debug.state.HasExitCode || w.debug.state.ExitCode != 0 || w.debug.inspection != nil {
		t.Fatalf("Motty did not exit the editor cleanly: %s, %s", w.debugStatus(), output.String())
	}
	checkScratch()
	if status := service.Status(); status.Phase != "Ready" || status.Restarts != 0 {
		t.Fatalf("gopls after debugging: %+v", status)
	}
}
