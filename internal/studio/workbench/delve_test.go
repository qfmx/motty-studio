package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/dap"
	"motty/internal/studio/delve"
	"motty/internal/studio/document"
	"motty/internal/studio/editor"
)

func openDelveFixture(t *testing.T, command string) (*Workbench, *app.Driver) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "中文 Go package")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go.mod", "main.go"} {
		data, err := os.ReadFile(filepath.Join("..", "delve", "testdata", "sum", name))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, name), string(data))
	}
	config, err := delve.New(command, root)
	if err != nil {
		t.Fatal(err)
	}
	w, d := openWorkbench(t, DefaultLayout())
	w.ConfigureDelve(config)
	t.Cleanup(w.CloseDebugger)
	w.OpenPath(filepath.Join(root, "main.go"))
	waitFile(t, w, d)
	if !w.canDebug() || w.debug.session != nil || w.debug.starting != nil {
		t.Fatalf("opening a trusted file should enable but not launch: %s", w.debugStatus())
	}
	return w, d
}

func waitDebug(t *testing.T, w *Workbench, d *app.Driver, reason string, ready func() bool) {
	t.Helper()
	timeout := 70 * time.Second
	if w.debug.config.Root != "" {
		timeout = 6 * time.Minute
	}
	deadline := time.After(timeout)
	for {
		if err := d.Pump(); err != nil {
			t.Fatal(err)
		}
		if ready() {
			return
		}
		if w.debug.state.Phase == dap.Failed || w.debug.state.Phase == dap.Ended && w.debug.cancel == nil {
			t.Fatalf("ended before %s: %+v", reason, w.debug.state)
		}
		select {
		case <-d.Wakes():
		case <-deadline:
			t.Fatalf("timed out waiting for %s: %s, state=%+v", reason, w.debugStatus(), w.debug.state)
		}
	}
}

func TestDebugOnlyLaunchesSavedTrustedSource(t *testing.T) {
	if _, err := delve.New("dlv", t.TempDir()); err == nil {
		t.Fatal("relative debugger path accepted")
	}
	w, d := openDelveFixture(t, filepath.Join(t.TempDir(), "missing-dlv"))
	if err := d.Type("// unsaved\n"); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Debug")
	if !requireHit(t, d, "Start Debugging").Disabled {
		t.Fatal("debugging unsaved files should be disabled")
	}
	click(t, d, "Undo")
	writeFile(t, w.doc.Path(), "package main\n")
	click(t, d, "Start Debugging")
	waitDebug(t, w, d, "external change rejection", func() bool { return w.debug.state.Phase == dap.Failed })
	if w.debug.state.Failure != document.ErrConflict.Error() {
		t.Fatalf("should check the disk source before starting the tool: %s", w.debugStatus())
	}
	other := filepath.Join(t.TempDir(), "main.go")
	writeFile(t, other, "package main\n")
	w.OpenPath(other)
	waitFile(t, w, d)
	if w.canDebug() || !requireHit(t, d, "Start Debugging").Disabled {
		t.Fatal("launch became available outside the trusted package")
	}
}

func testedDelve(t *testing.T) string {
	t.Helper()
	command := os.Getenv("STUDIO_TEST_DLV")
	if command == "" {
		t.Skip("set STUDIO_TEST_DLV to the pinned Delve executable")
	}
	if !filepath.IsAbs(command) {
		t.Fatal("STUDIO_TEST_DLV must be absolute")
	}
	profile := t.TempDir()
	t.Setenv("APPDATA", profile)
	t.Setenv("XDG_CONFIG_HOME", profile)
	version, err := exec.Command(command, "version").Output()
	if err != nil || !strings.Contains(string(version), "Version: "+delve.TestedVersion+"\n") {
		t.Fatalf("need Delve %s: %s (%v)", delve.TestedVersion, version, err)
	}
	return command
}

func TestDelveLifecycle(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	tmp := t.TempDir()
	for _, name := range []string{"TEMP", "TMP", "TMPDIR"} {
		t.Setenv(name, tmp)
	}
	checkCleanup := func() {
		t.Helper()
		entries, err := os.ReadDir(tmp)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), "motty-studio-dlv-") {
				t.Fatalf("leftover debug output: %s", entry.Name())
			}
		}
	}
	w.startDebug()
	w.CloseDebugger() // no event pump during window teardown
	checkCleanup()

	file := w.doc.Path()
	const sleeping = "package main\nimport (\"fmt\"; \"time\")\nfunc main() {\n\tfmt.Println(\"ready\")\n\ttime.Sleep(30*time.Second)\n}\n"
	w.closeDocuments(false)
	writeFile(t, file, sleeping)
	w.OpenPath(file)
	waitFile(t, w, d)
	click(t, d, "Start Debugging")
	waitDebug(t, w, d, "program output", func() bool {
		for _, out := range w.debug.state.Output {
			if out.Category == "stdout" && strings.Contains(out.Text, "ready") {
				return w.debug.canControl(dap.Pause)
			}
		}
		return false
	})
	click(t, d, "Pause")
	waitDebug(t, w, d, "explicit pause", func() bool {
		p := w.debug.inspection
		return w.debug.canControl(dap.Continue) && p != nil && p.threadQuery.done == nil && p.stackQuery.done == nil
	})
	frame := w.debug.inspection.frame()
	if (frame == nil || !sameFilePath(file, filepath.Clean(frame.Source.Path))) && w.doc.ExecutionLine() != 0 {
		t.Fatal("a foreign runtime frame was painted on the open file")
	}
	shortcut(t, d, '2')
	if err := d.Type("// modified\n"); err != nil {
		t.Fatal(err)
	}
	waitDebug(t, w, d, "stop on edit", func() bool { return w.debug.cancel == nil })
	if w.debug.state.Phase != dap.Ended || !w.doc.Dirty() || w.doc.ExecutionLine() != 0 {
		t.Fatalf("source changed during pause: %+v", w.debug.state)
	}
	expectFile(t, file, sleeping)
	checkCleanup()
	click(t, d, "Undo")
	click(t, d, "Start Debugging")
	waitDebug(t, w, d, "running target", func() bool { return w.debug.canControl(dap.Pause) })
	session := w.debug.session
	w.CloseDebugger()
	select {
	case <-session.Done():
		if state := session.Snapshot(); state.Phase != dap.Ended {
			t.Fatalf("close while running: %+v", state)
		}
	default:
		t.Fatal("window teardown returned before the adapter was reaped")
	}
	checkCleanup()
}

func TestDelveWorkspace(t *testing.T) {
	w, d := openDelveFixture(t, testedDelve(t))
	key := func(k gfx.Key, mods gfx.Modifiers) {
		t.Helper()
		if err := d.Key(k, mods); err != nil {
			t.Fatal(err)
		}
	}
	toggle := func(statement string) { breakAt(t, w, d, statement) }
	pausedAt := func(line int) bool { return w.debug.canControl(dap.Next) && w.doc.ExecutionLine() == line }
	toggle("result :=")
	key(gfx.KeyF9, ui.Shift)
	waitDebug(t, w, d, "sum breakpoint", func() bool { return pausedAt(6) })
	if w.debug.state.Stop.Reason != "breakpoint" || w.doc.Breakpoints()[0].State != editor.BreakpointVerified {
		t.Fatalf("breakpoint not bound: %+v", w.debug.state)
	}
	click(t, d, "Step Over")
	waitDebug(t, w, d, "return after step", func() bool { return pausedAt(7) })
	toggle("result :=")
	waitDebug(t, w, d, "cleared breakpoints", func() bool { return len(w.debug.state.Breakpoints) == 0 })
	toggle("fmt.Println")
	waitDebug(t, w, d, "new verified breakpoint", func() bool {
		return w.doc.Breakpoints()[0].State == editor.BreakpointVerified && w.debug.canControl(dap.Continue)
	})
	key(gfx.KeyF9, 0)
	waitDebug(t, w, d, "second breakpoint", func() bool { return pausedAt(12) })
	click(t, d, "Continue")
	waitDebug(t, w, d, "normal exit", func() bool { return w.debug.cancel == nil })
	state := w.debug.state
	var stdout strings.Builder
	for _, out := range state.Output {
		if out.Category == "stdout" {
			stdout.WriteString(out.Text)
		}
	}
	// Delve also sends build progress to the stdout category.
	if state.Phase != dap.Ended || !state.HasExitCode || state.ExitCode != 0 || !strings.HasSuffix("\n"+strings.TrimSpace(stdout.String()), "\n5") ||
		w.doc.ExecutionLine() != 0 || w.doc.Breakpoints()[0].State != editor.BreakpointPending {
		t.Fatalf("unexpected program output, exit or markers: %+v", state)
	}
	toggle("fmt.Println")
	toggle("answer :=")
	click(t, d, "Start Debugging")
	waitDebug(t, w, d, "sum call", func() bool { return pausedAt(11) })
	click(t, d, "Step Into")
	waitDebug(t, w, d, "inside sum", func() bool { return pausedAt(5) || pausedAt(6) })
	click(t, d, "Step Out")
	waitDebug(t, w, d, "back in main", func() bool { return pausedAt(11) || pausedAt(12) })
	click(t, d, "Stop")
	waitDebug(t, w, d, "disconnect", func() bool { return w.debug.cancel == nil })
	if w.debug.state.Phase != dap.Ended || w.doc.ExecutionLine() != 0 || w.doc.Breakpoints()[0].State != editor.BreakpointPending {
		t.Fatalf("explicit stop: %+v", w.debug.state)
	}
}
