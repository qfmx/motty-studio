package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

func prefWorkbench(t *testing.T, dir string) (*Workbench, *app.Driver) {
	t.Helper()
	w, d := openWorkbench(t, DefaultLayout())
	w.LoadPreferences(dir)
	t.Cleanup(func() {
		w.ShutdownProject()
		if err := w.ClosePreferences(); err != nil {
			t.Error(err)
		}
	})
	w.files.wake()
	if err := d.Pump(); err != nil {
		t.Fatal(err)
	}
	return w, d
}
func typeString(t *testing.T, d *app.Driver, value string) {
	t.Helper()
	if err := d.Type(value); err != nil {
		t.Fatal(err)
	}
}
func changeText(t *testing.T, d *app.Driver, label, old, value string) {
	t.Helper()
	click(t, d, label)
	if err := d.SelectText(0, len(old)); err != nil {
		t.Fatal(err)
	}
	typeString(t, d, value)
}
func TestST016SearchApplyResetAndConflicts(t *testing.T) {
	profile := t.TempDir()
	w, d := prefWorkbench(t, profile)
	if handled, err := d.ShortcutChord(ui.Primary|ui.Alt, 's'); err != nil || !handled {
		t.Fatal("settings shortcut", err)
	}
	typeString(t, d, "toggle project")
	if _, ok := hit(d, "Font size"); ok {
		t.Fatal("search did not filter settings")
	}
	changeText(t, d, "Toggle Project shortcut", "Ctrl+B", "Ctrl+S")
	click(t, d, "Apply")
	if !w.prefs.dialog.open || !strings.Contains(w.prefs.dialog.warning, "conflicts") {
		t.Fatalf("no conflict warning: %#v", w.prefs.dialog)
	}
	changeText(t, d, "Toggle Project shortcut", "Ctrl+S", "Ctrl+M")
	click(t, d, "Apply")
	if w.prefs.dialog.open || w.commandLabel("toggleProject") != "Ctrl+M" {
		t.Fatal(w.prefs.dialog.warning, w.commandLabel("toggleProject"))
	}
	shortcut(t, d, 'm')
	if !w.layout.ProjectHidden {
		t.Fatal("rebound shortcut did not run")
	}
	click(t, d, "Settings")
	click(t, d, "Restore Defaults")
	click(t, d, "Cancel")
	if w.commandLabel("toggleProject") != "Ctrl+M" {
		t.Fatal("cancel applied edits")
	}
	if err := w.ClosePreferences(); err != nil {
		t.Fatal(err)
	}
	w2, d2 := prefWorkbench(t, profile)
	shortcut(t, d2, 'm')
	if !w2.layout.ProjectHidden {
		t.Fatal("binding did not survive restart")
	}
	click(t, d2, "File")
	click(t, d2, "Settings…")
	click(t, d2, "Restore Defaults")
	click(t, d2, "Apply")
	shortcut(t, d2, 'b')
	if w2.layout.ProjectHidden {
		t.Fatal("defaults did not restore Ctrl+B")
	}
}

// The same command is available on the toolbar behind the palette.
func clickOverlay(t *testing.T, d *app.Driver, label string) {
	t.Helper()
	target := requireHit(t, d, label)
	for _, h := range d.Snapshot().Hits {
		if h.Label == label && !h.IsLabel && !h.ID.IsZero() && h.Layer > target.Layer {
			target = h
		}
	}
	if err := d.Click(center(target.Bounds)); err != nil {
		t.Fatal(err)
	}
}
func TestST016ProjectThemeAndCommandSearch(t *testing.T) {
	dir := t.TempDir()
	w, d := prefWorkbench(t, t.TempDir())
	pickFolder(t, w, d, "Open Folder", dir)
	typeString(t, d, "// unsaved\n")
	doc := w.doc
	if handled, err := d.ShortcutChord(ui.Primary|ui.Shift, 'a'); err != nil || !handled {
		t.Fatal("command shortcut", err)
	}
	typeString(t, d, "settings")
	clickOverlay(t, d, "Settings")
	if !w.prefs.dialog.open {
		t.Fatal("command failed to open settings")
	}
	click(t, d, "Project")
	click(t, d, "Theme")
	click(t, d, "Dark")
	click(t, d, "Font size")
	click(t, d, "12")
	click(t, d, "Apply")
	if *w.Theme() != ui.DarkTheme() || w.prefs.effective["fontSize"] != "12" || w.prefs.config.Effective("")["theme"] != "System" {
		t.Fatal(w.prefs.effective, w.prefs.dialog.warning)
	}
	if w.doc != doc || w.doc.Text() != "// unsaved\n" || !w.doc.Dirty() {
		t.Fatal("applying preferences discarded text")
	}
	click(t, d, "Close Project")
	click(t, d, "Discard")
	waitFile(t, w, d)
	if w.prefs.effective["theme"] != "System" {
		t.Fatal("project settings leaked")
	}
	pickFolder(t, w, d, "Open Folder", dir)
	if w.prefs.effective["theme"] != "Dark" {
		t.Fatal("reopening did not reapply overrides")
	}
	click(t, d, "Settings")
	click(t, d, "Project")
	click(t, d, "Restore Defaults")
	click(t, d, "Apply")
	if w.prefs.effective["fontSize"] != "14" || len(w.prefs.config.Projects) != 0 {
		t.Fatal("project defaults did not remove overrides")
	}
}
func TestST016RecentProjects(t *testing.T) {
	profile := t.TempDir()
	w, d := prefWorkbench(t, profile)
	root := t.TempDir()
	a, b := filepath.Join(root, "DemoA"), filepath.Join(root, "DemoB")
	if err := os.Mkdir(a, 0700); err != nil {
		t.Fatal(err)
	}
	pickFolder(t, w, d, "Open Folder", a)
	pickFolder(t, w, d, "Switch Folder", a)
	typeString(t, d, "draft")
	pickFolder(t, w, d, "Switch Folder", root)
	click(t, d, "Cancel")
	if len(w.prefs.history.Projects) != 1 {
		t.Fatal("duplicate or canceled visit entered history")
	}
	click(t, d, "Close Project")
	click(t, d, "Discard")
	waitFile(t, w, d)
	click(t, d, "Manage Recent")
	click(t, d, "Pin")
	click(t, d, "Done")
	if err := w.ClosePreferences(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	other, d2 := prefWorkbench(t, profile)
	if !other.prefs.history.Projects[0].Pinned {
		t.Fatal("lost pin")
	}
	click(t, d2, "DemoA")
	waitFile(t, other, d2)
	if other.folder.current != nil || len(other.prefs.unavailable) == 0 {
		t.Fatal("missing path opened or not flagged")
	}
	click(t, d2, "Manage Recent")
	if err := d2.QueueOpenDirectory(b, nil); err != nil {
		t.Fatal(err)
	}
	click(t, d2, "Locate…")
	waitFile(t, other, d2)
	if other.folder.current != nil || !other.prefs.recentOpen {
		t.Fatal("locating a project should not open it")
	}
	click(t, d2, "Done")
	click(t, d2, "DemoB")
	waitFile(t, other, d2)
	if requireProject(t, other, b).Trusted() {
		t.Fatal("reopened project inherited trust")
	}
	pickFolder(t, other, d2, "Switch Folder", root)
	click(t, d2, "File")
	click(t, d2, "Recent Projects…")
	click(t, d2, "Clear Recent…")
	click(t, d2, "Clear Unpinned")
	if len(other.prefs.history.Projects) != 1 || !other.prefs.history.Projects[0].Pinned {
		t.Fatal("clear removed pinned entry")
	}
	click(t, d2, "Unpin")
	click(t, d2, "Remove")
	click(t, d2, "Done")
	if len(other.prefs.history.Projects) != 0 {
		t.Fatal("remove failed")
	}
	if _, err := os.Stat(b); err != nil {
		t.Fatal("remove touched directory", err)
	}
}

func TestST016DamagedProfileAndSmallWindow(t *testing.T) {
	profile := t.TempDir()
	bad := filepath.Join(profile, "settings.json")
	writeFile(t, bad, "{invalid}")
	w, d := openWorkbench(t, DefaultLayout())
	w.LoadPreferences(profile)
	t.Cleanup(func() { w.ShutdownProject(); w.ClosePreferences() })
	if w.prefs.configFile.Err() == nil || w.prefs.effective["fontSize"] != "14" {
		t.Fatal("no fallback")
	}
	if err := d.Resize(MinWidth, MinHeight); err != nil {
		t.Fatal(err)
	}
	click(t, d, "File")
	click(t, d, "Settings…")
	typeString(t, d, "font size")
	click(t, d, "Font size")
	click(t, d, "12")
	click(t, d, "Apply")
	if w.prefs.effective["fontSize"] != "12" {
		t.Fatal("temporary preferences unavailable")
	}
	dir := t.TempDir()
	pickFolder(t, w, d, "Open Folder", dir)
	if handled, err := d.ShortcutChord(ui.Primary|ui.Alt, 'o'); err != nil || !handled {
		t.Fatal("recent shortcut", err)
	}
	click(t, d, "Pin")
	click(t, d, "Done")
	if err := w.ClosePreferences(); err == nil {
		t.Fatal("expected preserved settings warning")
	}
	expectFile(t, bad, "{invalid}")
	if w.prefs.historyFile.Err() != nil {
		t.Fatal(w.prefs.historyFile.Err())
	}
	if _, err := os.Stat(filepath.Join(profile, "recent.json")); err != nil {
		t.Fatal(err)
	}
}

func TestST016HistoryFallbackAndProjectReload(t *testing.T) {
	profile, project := t.TempDir(), t.TempDir()
	bad := filepath.Join(profile, "recent.json")
	writeFile(t, bad, `{"version":999}`)
	w, d := openWorkbench(t, DefaultLayout())
	w.LoadPreferences(profile)
	t.Cleanup(func() { w.ShutdownProject(); w.ClosePreferences() })
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click(t, d, "History warning")
	click(t, d, "Done")
	pickFolder(t, w, d, "Open Folder", project)
	click(t, d, "Settings")
	click(t, d, "Theme")
	click(t, d, "Light")
	click(t, d, "Project")
	click(t, d, "Theme")
	click(t, d, "Dark")
	click(t, d, "Apply")
	if err := w.ClosePreferences(); err == nil || w.prefs.configFile.Err() != nil {
		t.Fatal("history and preferences should fail independently", err)
	}
	expectFile(t, bad, `{"version":999}`)
	next, d2 := openWorkbench(t, DefaultLayout())
	next.LoadPreferences(profile)
	t.Cleanup(func() { next.ShutdownProject(); next.ClosePreferences() })
	if *next.Theme() != ui.LightTheme() {
		t.Fatal("user theme not persisted")
	}
	pickFolder(t, next, d2, "Open Folder", project)
	if *next.Theme() != ui.DarkTheme() {
		t.Fatal("project theme not persisted")
	}
	click(t, d2, "Settings")
	click(t, d2, "Project")
	click(t, d2, "Restore Defaults")
	click(t, d2, "Apply")
	if *next.Theme() != ui.LightTheme() {
		t.Fatal("clearing project override did not restore user theme")
	}
}
