package workbench

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"motty/internal/studio/dap"
	"motty/internal/studio/delve"
	"motty/internal/studio/editor"
)

func breakpointRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func readBreakpointProfile(t *testing.T, path string) breakpointProfile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v breakpointProfile
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if err := v.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"verified", "boundLine", "adapterId", "variables", "processId", "trusted", "output", "secret source text"} {
		if strings.Contains(string(data), field) {
			t.Fatalf("unexpected field %s: %s", field, data)
		}
	}
	return v
}

func TestBreakpointPersistenceAcrossProjectsAndRestart(t *testing.T) {
	profile, root, other := t.TempDir(), breakpointRoot(t), breakpointRoot(t)
	a := filepath.Join(root, "main.go")
	b := filepath.Join(root, "中文 dir", "sum.go")
	if err := os.Mkdir(filepath.Dir(b), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{a, b} {
		writeFile(t, path, "package main\nfunc f(){\n println(1) // secret source text\n}\n")
	}
	w, d := prefWorkbench(t, profile)
	pickFolder(t, w, d, "Open Folder", root)
	openPointFile(t, w, d, a)
	breakAt(t, w, d, "println")
	id := w.doc.Breakpoints()[0].ID
	w.doc.SetBreakpointBinding(3, 4, editor.BreakpointVerified)
	openPointFile(t, w, d, b)
	breakAt(t, w, d, "println")
	w.changePoints(sourceKey(b), false, 0, "Disable", 0)
	// Switch immediately, before the debounce expires. The next workspace
	// must not receive either the definitions or a late save.
	pickFolder(t, w, d, "Switch Folder", other)
	if w.points.count != 0 {
		t.Fatal("project leaked")
	}
	path := (breakpointScope{root: root}).path(profile)
	v := readBreakpointProfile(t, path)
	if len(v.Points) != 2 || len(v.Fingerprints) != 2 || v.Points[0].Path != "main.go" || v.Points[1].Path != "中文 dir/sum.go" || *v.Points[1].Enabled {
		t.Fatal(v)
	}
	if _, err := os.Stat(filepath.Join(root, "debug.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrote in repository")
	}
	pickFolder(t, w, d, "Switch Folder", root)
	if w.points.count != 2 || w.folder.current.Trusted() || w.debug.cancel != nil {
		t.Fatal(w.points, w.bpDisk.err())
	}
	openPointFile(t, w, d, a)
	if p := w.doc.Breakpoints()[0]; p.ID != id || p.State != editor.BreakpointPending || p.Line != 3 || p.BoundLine != 0 {
		t.Fatal(p)
	}
	click(t, d, "Close Project")
	waitFile(t, w, d)
	if w.points.count != 0 {
		t.Fatal("project not detached")
	}
	if err := w.ClosePreferences(); err != nil {
		t.Fatal(err)
	}
	w2, d2 := prefWorkbench(t, profile)
	pickFolder(t, w2, d2, "Open Folder", root)
	openPointFile(t, w2, d2, b)
	if p := w2.doc.Breakpoints()[0]; p.State != editor.BreakpointDisabled {
		t.Fatal(p)
	}
	click(t, d2, "Debug")
	click(t, d2, "Breakpoints")
	click(t, d2, "Clear All")
	click(t, d2, "Remove Breakpoints")
	allowed := false
	w2.RequestClose(func() { allowed = true })
	waitFile(t, w2, d2)
	if !allowed || len(readBreakpointProfile(t, path).Points) != 0 {
		t.Fatal("exit did not flush final clear")
	}
}

func TestBreakpointPersistenceDraftAndFingerprint(t *testing.T) {
	profile, root := t.TempDir(), breakpointRoot(t)
	file := filepath.Join(root, "main.go")
	writeFile(t, file, "package main\nfunc f(){}\n")
	w, d := prefWorkbench(t, profile)
	pickFolder(t, w, d, "Open Folder", root)
	openPointFile(t, w, d, file)
	breakAt(t, w, d, "func f")
	if err := d.SelectText(0, 0); err != nil {
		t.Fatal(err)
	}
	typeString(t, d, "// draft\n")
	if w.doc.Breakpoints()[0].Line != 3 {
		t.Fatal("expected draft move")
	}
	// A separate panel change must not persist a transient editor position.
	w.persistBreakpoints()
	if err := w.bpDisk.file.Flush(); err != nil {
		t.Fatal(err)
	}
	path := w.bpDisk.scope.path(profile)
	if v := readBreakpointProfile(t, path); v.Points[0].Line != 2 {
		t.Fatal(v)
	}
	shortcut(t, d, 's')
	waitFile(t, w, d)
	if err := w.ClosePreferences(); err != nil {
		t.Fatal(err)
	}
	if v := readBreakpointProfile(t, path); v.Points[0].Line != 3 || v.Fingerprints["main.go"] != w.doc.DiskStamp().Fingerprint() {
		t.Fatal(v)
	}
	writeFile(t, file, "// other\npackage main\nfunc g(){}\n")
	w2, d2 := prefWorkbench(t, profile)
	pickFolder(t, w2, d2, "Open Folder", root)
	key := sourceKey(file)
	if !w2.points.files[key].stale {
		t.Fatal("changed content accepted")
	}
	openPointFile(t, w2, d2, file)
	click(t, d2, "Debug")
	click(t, d2, "Breakpoints")
	click(t, d2, "Confirm Lines")
	if w2.points.files[key].stale {
		t.Fatal("did not confirm")
	}
	if err := w2.ClosePreferences(); err != nil {
		t.Fatal(err)
	}
	if v := readBreakpointProfile(t, path); v.Fingerprints["main.go"] != w2.doc.DiskStamp().Fingerprint() {
		t.Fatal(v)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	disk, store := openBreakpointStorage(profile, breakpointScope{root: root}, nil)
	defer disk.file.Close()
	if !store.files[key].stale || store.count != 1 {
		t.Fatal("missing file lost or trusted")
	}
}

func TestBreakpointPersistenceRejectsDamagedProfile(t *testing.T) {
	profile, root := t.TempDir(), breakpointRoot(t)
	scope := breakpointScope{root: root}
	path := scope.path(profile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const valid = `{"version":1,"breakpoints":[{"id":"bp-1","path":"main.go","line":2,"enabled":true,"kind":"stop"}]}`
	for _, bad := range []string{"", `{`, `{"version":1}`, `{"version":2,"breakpoints":[]}`, strings.Replace(valid, "main.go", "../out.go", 1), strings.Replace(valid, "main.go", "/absolute.go", 1), strings.Replace(valid, "main.go", "C:/absolute.go", 1), strings.Replace(valid, `"line":2`, `"line":0`, 1), strings.Replace(valid, `"enabled":true,`, "", 1), valid + " {}"} {
		writeFile(t, path, bad)
		disk, store := openBreakpointStorage(profile, scope, nil)
		if disk.err() == nil || store.count != 0 {
			t.Fatalf("accepted %s", bad)
		}
		disk.file.Save(breakpointProfile{Version: 1, Points: []storedBreakpoint{}})
		disk.file.Close()
		expectFile(t, path, bad)
	}
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc f(){}\n")
	writeFile(t, path, valid)
	disk, store := openBreakpointStorage(profile, scope, nil)
	defer disk.file.Close()
	if disk.err() != nil || store.count != 1 || !store.files[sourceKey(filepath.Join(root, "main.go"))].stale {
		t.Fatal("legacy entry must be reviewed", disk.err())
	}
}

func TestBreakpointPersistenceConflictAndRetry(t *testing.T) {
	profile, root := t.TempDir(), breakpointRoot(t)
	file := filepath.Join(root, "main.go")
	writeFile(t, file, "package main\nfunc f(){}\n")
	w, d := prefWorkbench(t, profile)
	pickFolder(t, w, d, "Open Folder", root)
	openPointFile(t, w, d, file)
	path := w.bpDisk.scope.path(profile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	lock := path + ".lock"
	writeFile(t, lock, "busy")
	breakAt(t, w, d, "func f")
	click(t, d, "Close Project")
	waitFile(t, w, d)
	if !w.bpView.saveFailed || w.folder.current == nil || w.points.count != 1 {
		t.Fatal("lost project on failed write")
	}
	click(t, d, "Stay")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	click(t, d, "Retry Save")
	if err := w.bpDisk.file.Flush(); err != nil {
		t.Fatal(err)
	}
	if len(readBreakpointProfile(t, path).Points) != 1 {
		t.Fatal("retry lost changes")
	}
	second, store := openBreakpointStorage(profile, w.bpDisk.scope, nil)
	defer second.file.Close()
	w.changePoints(sourceKey(file), false, 0, "Disable", 0)
	if err := w.bpDisk.file.Flush(); err != nil {
		t.Fatal(err)
	}
	store.put(breakpointFile{path: file})
	second.file.Save(store.snapshot(second.scope))
	if err := second.file.Flush(); err == nil || !strings.Contains(err.Error(), "outside Studio") {
		t.Fatal(err)
	}
	if v := readBreakpointProfile(t, path); len(v.Points) != 1 || *v.Points[0].Enabled {
		t.Fatal("overwrote another window")
	}
}

func TestBreakpointPersistenceScopeAndDebounce(t *testing.T) {
	profile, root := t.TempDir(), breakpointRoot(t)
	w, d := prefWorkbench(t, profile)
	config, err := delve.New(filepath.Join(root, "unused"), root)
	if err != nil {
		t.Fatal(err)
	}
	w.ConfigureDelve(config)
	file := filepath.Join(root, "x.go")
	writeFile(t, file, "package main\nfunc f(){}\n")
	openPointFile(t, w, d, file)
	breakAt(t, w, d, "func f")
	path := w.bpDisk.scope.path(profile)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("expected pending debounce")
	}
	w.changePoints(sourceKey(file), false, 0, "Disable", 0)
	timeout := time.After(4 * time.Second)
	for {
		select {
		case <-d.Wakes():
			if _, err := os.Stat(path); err == nil {
				goto written
			}
		case <-timeout:
			t.Fatal("no asynchronous write", w.bpDisk.err())
		}
	}
written:
	if v := readBreakpointProfile(t, path); *v.Points[0].Enabled {
		t.Fatal("did not coalesce")
	}
	tree, store := openBreakpointStorage(profile, breakpointScope{root: root}, nil)
	defer tree.file.Close()
	if store.count != 0 {
		t.Fatal("tree and package shared state")
	}
}

func TestDelveBreakpointPersistenceRestart(t *testing.T) {
	profile := t.TempDir()
	w, d := openDelveFixture(t, testedDelve(t))
	cfg := *w.debug.config
	w.LoadPreferences(profile)
	main := w.doc.Path()
	other := filepath.Join(cfg.Dir, "sum.go")
	w.closeDocuments(false)
	writeFile(t, main, "package main\nfunc main(){\n answer:=sum(2,3)\n println(answer)\n}\n")
	writeFile(t, other, "package main\nfunc sum(a,b int)int{\n result:=a+b\n return result\n}\n")
	openPointFile(t, w, d, other)
	breakAt(t, w, d, "result:=")
	openPointFile(t, w, d, main)
	breakAt(t, w, d, "answer:=")
	if err := w.ClosePreferences(); err != nil {
		t.Fatal(err)
	}
	w2, d2 := prefWorkbench(t, profile)
	w2.ConfigureDelve(cfg)
	t.Cleanup(w2.CloseDebugger)
	openPointFile(t, w2, d2, main)
	if w2.points.count != 2 || w2.debug.session != nil || w2.debug.starting != nil || w2.doc.Breakpoints()[0].State != editor.BreakpointPending {
		t.Fatal(w2.points, w2.bpDisk.err())
	}
	click(t, d2, "Debug")
	click(t, d2, "Start Debugging")
	waitInspection(t, w2, d2)
	if w2.doc.ExecutionLine() != 3 || len(w2.debug.bindings) != 2 {
		t.Fatal(w2.debug.state)
	}
	click(t, d2, "Continue")
	waitInspection(t, w2, d2)
	if !sameFilePath(filepath.Clean(w2.debug.inspection.frame().Source.Path), other) || w2.debug.state.Phase != dap.Paused {
		t.Fatal(w2.debug.state)
	}
	click(t, d2, "Open Source")
	waitFile(t, w2, d2)
	if w2.doc.Path() != other || w2.doc.ExecutionLine() != 3 {
		t.Fatal(w2.doc.Path(), w2.doc.ExecutionLine())
	}
}

func TestBreakpointPersistenceClearDuringDraft(t *testing.T) {
	profile, root := t.TempDir(), breakpointRoot(t)
	file := filepath.Join(root, "main.go")
	writeFile(t, file, "package main\nfunc f(){}\n")
	w, d := prefWorkbench(t, profile)
	pickFolder(t, w, d, "Open Folder", root)
	openPointFile(t, w, d, file)
	breakAt(t, w, d, "func f")
	if err := d.SelectText(0, 0); err != nil {
		t.Fatal(err)
	}
	typeString(t, d, "// unsaved\n")
	w.changePoints("", true, 0, "Disable", 0)
	if err := w.bpDisk.file.Flush(); err != nil {
		t.Fatal(err)
	}
	path := w.bpDisk.scope.path(profile)
	if v := readBreakpointProfile(t, path); *v.Points[0].Enabled || v.Points[0].Line != 2 {
		t.Fatal(v)
	}
	click(t, d, "Debug")
	click(t, d, "Breakpoints")
	click(t, d, "Clear All")
	click(t, d, "Remove Breakpoints")
	click(t, d, "Close Project")
	click(t, d, "Discard")
	waitFile(t, w, d)
	if v := readBreakpointProfile(t, path); len(v.Points) != 0 {
		t.Fatal("clear undone by discard", v)
	}
}

func TestBreakpointPersistenceRefusesLinkedSource(t *testing.T) {
	profile, root, outside := t.TempDir(), breakpointRoot(t), breakpointRoot(t)
	writeFile(t, filepath.Join(outside, "x.go"), "package main\n")
	if err := os.Symlink(outside, filepath.Join(root, "src")); err != nil {
		t.Skipf("directory symlink unavailable: %v", err)
	}
	scope := breakpointScope{root: root}
	path := scope.path(profile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const raw = `{"version":1,"breakpoints":[{"id":"bp-1","path":"src/x.go","line":1,"enabled":true,"kind":"stop"}]}`
	writeFile(t, path, raw)
	disk, store := openBreakpointStorage(profile, scope, nil)
	defer disk.file.Close()
	if disk.blocked == nil || store.count != 0 {
		t.Fatal("linked path was restored", store)
	}
	expectFile(t, path, raw)
}

func TestBreakpointPersistenceIgnoresOutOfScopeAndUntitled(t *testing.T) {
	profile, root, outside := t.TempDir(), breakpointRoot(t), breakpointRoot(t)
	w, d := prefWorkbench(t, profile)
	pickFolder(t, w, d, "Open Folder", root)
	breakAt(t, w, d, "")
	if w.points.count != 1 {
		t.Fatal("untitled marker missing")
	}
	file := filepath.Join(outside, "main.go")
	writeFile(t, file, "package main\nfunc f(){}\n")
	openPointFile(t, w, d, file)
	breakAt(t, w, d, "func f")
	if err := w.ClosePreferences(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(w.bpDisk.scope.path(profile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("out-of-scope definition written", err)
	}
}

func TestBreakpointPersistencePreservesExpressionsForNegotiation(t *testing.T) {
	root := breakpointRoot(t)
	scope := breakpointScope{root: root}
	writeFile(t, filepath.Join(root, "main.go"), "package main\nfunc f(){}\n")
	var v breakpointProfile
	raw := `{"version":1,"breakpoints":[{"id":"bp-7","path":"main.go","line":1,"enabled":true,"kind":"stop","condition":"a == 2"},{"id":"bp-9","path":"main.go","line":2,"enabled":true,"kind":"log","logMessage":"result={result}"}]}`
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	if err := v.Validate(); err != nil {
		t.Fatal(err)
	}
	store, err := v.restore(scope)
	if err != nil {
		t.Fatal(err)
	}
	if store.count != 2 || store.nextID != 9 {
		t.Fatal(store)
	}
	for _, f := range store.files {
		points := f.source().Points
		if len(points) != 2 || points[0].Condition != "a == 2" || points[1].LogMessage != "result={result}" {
			t.Fatal("lost expression before DAP negotiation", points)
		}
		for _, point := range points {
			if point.Unsupported(dap.Capabilities{}) == "" {
				t.Fatal("unnegotiated breakpoint accepted")
			}
		}
	}
	out, err := json.Marshal(store.snapshot(scope))
	if err != nil || string(out) != raw {
		t.Fatal(string(out), err)
	}
}

func TestBreakpointPersistenceSimultaneousWindows(t *testing.T) {
	profile, root := t.TempDir(), breakpointRoot(t)
	scope := breakpointScope{root: root}
	first, _ := openBreakpointStorage(profile, scope, nil)
	second, _ := openBreakpointStorage(profile, scope, nil)
	defer first.file.Close()
	defer second.file.Close()
	// Both windows read a missing profile. At most one may publish its snapshot.
	start := make(chan struct{})
	done := make(chan error, 2)
	for i, disk := range []breakpointStorage{first, second} {
		go func() {
			<-start
			enabled := true
			disk.file.Save(breakpointProfile{Version: 1, Points: []storedBreakpoint{{ID: "bp-1", Path: "main.go", Line: i + 1, Enabled: &enabled, Kind: "stop"}}})
			done <- disk.file.Flush()
		}()
	}
	close(start)
	a, b := <-done, <-done
	if (a == nil) == (b == nil) {
		t.Fatalf("expected one successful writer: %v / %v", a, b)
	}
	path := scope.path(profile)
	v := readBreakpointProfile(t, path)
	if len(v.Points) != 1 || v.Points[0].Line != 1 && v.Points[0].Line != 2 {
		t.Fatal(v)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 || entries[0].Name() != "debug.json" {
		t.Fatal("temporary files left", entries, err)
	}
}
