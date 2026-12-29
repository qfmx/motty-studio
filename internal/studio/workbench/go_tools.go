package workbench

import (
	"context"
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"
	"motty/internal/studio/delve"
	"motty/internal/studio/languages/golang"
	"motty/internal/studio/lsp"
	"motty/internal/studio/settings"
)

type toolDiscovery struct {
	cancel context.CancelFunc
	ready  <-chan goResult
	result golang.Toolset
	notice string
}

type goResult struct {
	set      golang.Toolset
	service  *lsp.Service
	debugger *delve.Config
	notice   string
}

func (w *Workbench) SetGoPaths(paths settings.Values) { w.explicit = paths }
func (w *Workbench) selectedTools() map[string]golang.Selection {
	selected := map[string]golang.Selection{}
	root := w.projectPath()
	for _, name := range settings.GoTools {
		for _, layer := range []struct {
			source string
			v      settings.Values
		}{{"Command line", w.explicit}, {"Project", w.prefs.config.Projects[root]}, {"User", w.prefs.config.User}} {
			if p := layer.v[name]; p != "" {
				selected[name] = golang.Selection{Path: p, Source: layer.source}
				break
			}
		}
	}
	return selected
}

func (w *Workbench) detachTools() {
	if w.discovery.cancel != nil {
		w.discovery.cancel()
		w.AttachLanguage(nil)
		w.debug.config = nil
		w.doc.OnDebugKey = nil
	}
	w.discovery = toolDiscovery{}
}

func (w *Workbench) detectTools() {
	session := w.folder.current
	if session == nil || w.files.busy || w.debug.cancel != nil {
		return
	}
	w.detachTools()
	selected := w.selectedTools()
	root := session.Root()
	wake := w.files.wake
	ready := make(chan goResult, 1)
	ctx, cancel := context.WithCancel(context.Background())
	w.discovery = toolDiscovery{cancel: cancel, ready: ready, notice: "Detecting Go tools…"}
	trusted := session.Trusted()
	var r goResult
	work := func() {
		defer func() { ready <- r; wake() }()
		pin, err := root.Pin(".")
		if err != nil {
			r.notice = err.Error()
			return
		}
		pin.Close()
		r.set = golang.Discover(ctx, root.Path(), selected, trusted)
		if ctx.Err() != nil || !trusted || r.set.Tools["go"].Problem != "" {
			return
		}
		pin, err = root.Pin(".")
		if err != nil {
			r.notice = err.Error()
			return
		}
		pin.Close()
		if t := r.set.Tools["gopls"]; t.Problem == "" {
			cfg := golang.Config(t.Path, root.Path())
			cfg.Env = append(cfg.Env, r.set.Env...)
			cfg.Wake = wake
			r.service, err = lsp.Start(ctx, cfg)
			if err != nil {
				r.notice = err.Error()
			}
		}
		if t := r.set.Tools["dlv"]; t.Problem == "" {
			cfg, err := delve.NewProject(t.Path, root.Path(), root.Path())
			if err == nil {
				cfg.Env = r.set.Env
				r.debugger = &cfg
			} else {
				r.notice = err.Error()
			}
		}
	}
	if trusted {
		session.StartTool(func(life context.Context) {
			stop := context.AfterFunc(life, cancel)
			defer stop()
			work()
			<-ctx.Done()
			if r.service != nil {
				r.service.Close()
			}
		})
	} else {
		go work()
	}
}

func (w *Workbench) wakeDiscovery() {
	select {
	case r := <-w.discovery.ready:
		w.discovery.ready = nil
		w.discovery.result = r.set
		w.discovery.notice = r.notice
		if w.folder.current != nil && w.folder.current.Trusted() {
			w.debug.config = r.debugger
			w.AttachLanguage(r.service)
		}
	default:
	}
}

func (w *Workbench) toolSettings(d *settingsDialog) {
	paneHeading("Go tools")
	for _, name := range settings.GoTools {
		d.setting(name, name+" executable", nil)
		if t, ok := w.discovery.result.Tools[name]; ok {
			ui.Text(strings.TrimSpace(fmt.Sprintf("%s %s · %s %s", t.Source, t.Path, t.Version, t.Problem))).FontSize(11).Ellipsis().EllipsisTooltip(true)
		}
	}
	label := "Detect & restart Go tools"
	if w.folder.current == nil || !w.folder.current.Trusted() {
		label = "Find paths only · trust to run"
	}
	if ui.Button(label).Small().Disabled(w.folder.current == nil || w.files.busy || w.debug.cancel != nil).Clicked() {
		ui.After(func() {
			filter, scope := d.query, d.scope
			w.applyDraft()
			if !d.open {
				w.detectTools()
				w.openSettings()
				w.prefs.dialog.query = filter
				w.prefs.dialog.load(scope)
			}
		})
	}
	if w.discovery.notice != "" {
		ui.Text(w.discovery.notice).FontSize(12)
	}
	if w.language.service != nil {
		ui.Text("gopls: " + w.language.service.Status().Phase).FontSize(12)
	}
}
