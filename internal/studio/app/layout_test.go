package studioapp

import (
	"os"
	"path/filepath"
	"testing"

	"motty/internal/studio/workbench"
)

func TestLayoutSaveAndRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "layout.json")
	if got, err := loadLayout(path); err != nil || got != workbench.DefaultLayout() {
		t.Fatalf("initial load = %+v, %v", got, err)
	}
	want := workbench.DefaultLayout()
	want.ProjectRatio = 0.30
	want.MainRatio = 0.61
	want.ProjectHidden = true
	want.ActiveTool = "build"
	for _, toolsHidden := range []bool{true, false} {
		want.ToolsHidden = toolsHidden
		if err := saveLayout(path, want); err != nil {
			t.Fatal(err)
		}
		if got, err := loadLayout(path); err != nil || got != want {
			t.Fatalf("reloaded layout = %+v, %v; want %+v", got, err, want)
		}
	}
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name() != "layout.json" {
		t.Fatalf("layout save left unexpected files behind: %v", files)
	}
}

func TestUnsupportedOrInvalidLayoutFallsBackWithoutChangingFile(t *testing.T) {
	for name, data := range map[string]string{
		"corrupt":     "{",
		"future":      `{"version":2,"project_ratio":0.3,"main_ratio":0.6,"active_tool":"run"}`,
		"invalid":     `{"version":1,"project_ratio":-1,"main_ratio":0.6,"active_tool":"run"}`,
		"unknown tab": `{"version":1,"project_ratio":0.3,"main_ratio":0.6,"active_tool":"unknown"}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "layout.json")
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := loadLayout(path); err == nil || got != workbench.DefaultLayout() {
				t.Fatalf("invalid layout load = %+v, %v", got, err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != data {
				t.Fatalf("load changed layout bytes: %q, %v", got, err)
			}
		})
	}
}
