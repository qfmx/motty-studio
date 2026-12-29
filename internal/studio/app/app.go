// Package studioapp owns the desktop lifecycle of Motty Studio.
package studioapp

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
	"motty/internal/studio/delve"
	"motty/internal/studio/lsp"
	"motty/internal/studio/workbench"
)

const studioName = "Motty Studio"

// Run opens the Studio window and blocks until it closes.
func Run(path string, language *lsp.Config, debugger *delve.Config) error {
	return RunWithTools(path, language, debugger, nil)
}

// RunWithTools records folder-only executable overrides without granting trust.
func RunWithTools(path string, language *lsp.Config, debugger *delve.Config, paths map[string]string) error {
	// A directory argument follows the same restricted flow as Open Folder.
	// Explicit tool flags retain their original single-file semantics.
	folder := false
	if path != "" {
		info, err := os.Stat(path)
		folder = err == nil && info.IsDir()
		if folder && (language != nil || debugger != nil) {
			return fmt.Errorf("open a source file, not a folder, when using explicit language or debug tools")
		}
	}
	profile, err := userProfile()
	if err != nil {
		return err
	}
	file, err := profile.openLog()
	if err != nil {
		return err
	}
	defer file.Close()
	logger := log.New(file, profileName+": ", log.LstdFlags)
	logger.Printf("config=%q cache=%q", profile.configDir, profile.cacheDir)

	layoutPath := filepath.Join(profile.configDir, "layout.json")
	initial, layoutErr := loadLayout(layoutPath)
	if layoutErr != nil {
		logger.Printf("using the default workbench layout without replacing %q: %v", layoutPath, layoutErr)
	}
	invalidator := new(app.Invalidator)
	window := workbench.New(initial, invalidator.Invalidate)
	defer window.ShutdownProject()
	window.LoadPreferences(profile.configDir)
	window.MonitorFiles()
	window.SetGoPaths(paths)
	defer func() {
		if err := window.ClosePreferences(); err != nil {
			logger.Printf("Studio preferences: %v", err)
		}
	}()
	if debugger != nil {
		window.ConfigureDelve(*debugger)
		defer window.CloseDebugger()
	}
	if language != nil {
		config := *language
		config.Wake = invalidator.Invalidate
		service, err := lsp.Start(context.Background(), config)
		if err != nil {
			return err
		}
		defer service.Close()
		window.AttachLanguage(service)
	}

	err = app.RunApplication(func(application *app.Application) error {
		application.OnQuitRequest(window.RequestClose)
		window.RefreshTheme()
		stopAppearance := app.WatchSystemAppearance(func() { window.RefreshTheme(); invalidator.Invalidate() })
		_, err := desktop.OpenWindow(application, app.Config{
			Title:          ProductName,
			WindowMode:     app.WindowCustomTitlebar,
			TitlebarHeight: workbench.TitlebarHeight,
			WindowControls: func() app.WindowControlsStyle {
				return app.WindowControlsStyle{Foreground: window.Theme().Foreground, Hover: window.Theme().Hover}
			},
			Class:          profileName,
			Width:          1250,
			Height:         780,
			MinWidth:       workbench.MinWidth,
			MinHeight:      workbench.MinHeight,
			Invalidator:    invalidator,
			OnWake:         window.Wake,
			OnFocusLost:    window.DismissCompletion,
			OnDeactivate:   window.DismissCompletion,
			OnCloseRequest: window.RequestClose,
			OnClosed:       stopAppearance,
		}, ui.PageConfig{View: window.View, Theme: window.Theme()})
		if err != nil {
			stopAppearance()
		}
		if err == nil {
			if folder {
				window.OpenProject(path)
			} else if path != "" {
				window.OpenPath(path)
			}
			logger.Printf("started pid=%d", os.Getpid())
		}
		return err
	})
	if err != nil {
		logger.Printf("application error: %v", err)
		return fmt.Errorf("run Studio: %w", err)
	}
	if layout := window.Layout(); layoutErr == nil && layout != initial {
		if err := saveLayout(layoutPath, layout); err != nil {
			logger.Printf("save workbench layout: %v", err)
		}
	}
	logger.Print("exiting normally")
	return nil
}
