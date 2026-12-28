package studioapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"motty/internal/studio/workbench"
)

const layoutVersion = 1

type layoutFile struct {
	Version int `json:"version"`
	workbench.Layout
}

func loadLayout(path string) (workbench.Layout, error) {
	fallback := workbench.DefaultLayout()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	var file layoutFile
	if err := json.Unmarshal(data, &file); err != nil {
		return fallback, err
	}
	if file.Version != layoutVersion {
		return fallback, fmt.Errorf("unsupported workbench layout version %d", file.Version)
	}
	if !file.Layout.Valid() {
		return fallback, errors.New("invalid workbench layout")
	}
	return file.Layout, nil
}

func saveLayout(path string, layout workbench.Layout) error {
	if !layout.Valid() {
		return errors.New("invalid workbench layout")
	}
	data, err := json.MarshalIndent(layoutFile{Version: layoutVersion, Layout: layout}, "", "  ")
	if err != nil {
		return err
	}
	// The profile is already created for logging. Rename a sibling so a failed
	// write never leaves a partly written layout in place of the previous one.
	file, err := os.CreateTemp(filepath.Dir(path), ".layout-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(append(data, '\n'))
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
