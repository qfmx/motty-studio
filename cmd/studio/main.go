//go:build darwin || windows || linux

package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"

	"github.com/vivaui/viva/app"
	studio "motty/internal/studio/app"
	"motty/internal/studio/delve"
	"motty/internal/studio/languages/golang"
	"motty/internal/studio/lsp"
)

func init() {
	// AppKit requires the application loop to run on the process's main thread.
	runtime.LockOSThread()
}

func main() {
	var config lsp.Config
	var sdk, gopls, dlv, debugDir, debugRoot, tags string
	flag.StringVar(&sdk, "go", "", "absolute path to the Go executable for a project folder")
	var sources []string
	flag.Func("lsp-source", "extra absolute directory for Go definition navigation only (repeatable)", func(path string) error {
		sources = append(sources, path)
		return nil
	})
	flag.StringVar(&tags, "go-tags", "", "comma-separated build tags for gopls and Delve")
	flag.StringVar(&debugRoot, "debug-root", "", "absolute trusted Go source tree containing -debug-dir (optional)")
	flag.StringVar(&dlv, "dlv", "", "absolute path to an installed Delve (single-file mode requires -debug-dir)")
	flag.StringVar(&debugDir, "debug-dir", "", "absolute path to a trusted Go main package to debug with -dlv")
	flag.StringVar(&gopls, "gopls", "", "absolute path to an installed gopls (single-file mode requires -lsp-root)")
	flag.StringVar(&config.Command, "lsp-command", "", "absolute path to a trusted local stdio language server (optional)")
	flag.StringVar(&config.Root, "lsp-root", "", "absolute path to the trusted workspace supplied to the server")
	flag.Func("lsp-arg", "argument passed to the language server (repeatable)", func(arg string) error {
		config.Args = append(config.Args, arg)
		return nil
	})
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: studio [options] [file] | studio <folder>")
		flag.PrintDefaults()
	}
	flag.Parse()
	var paths map[string]string
	if info, err := os.Stat(flag.Arg(0)); err == nil && info.IsDir() && config.Root == "" && debugDir == "" && debugRoot == "" && tags == "" {
		paths = map[string]string{"go": sdk, "gopls": gopls, "dlv": dlv}
		gopls, dlv = "", ""
	} else if sdk != "" {
		flag.Usage()
		os.Exit(2)
	}
	var language *lsp.Config
	if gopls != "" {
		if config.Command != "" || len(config.Args) != 0 || config.Root == "" {
			flag.Usage()
			os.Exit(2)
		}
		config = golang.Config(gopls, config.Root)
		config.DefinitionRoots = sources
	} else if len(sources) > 0 {
		flag.Usage()
		os.Exit(2)
	}
	if config.Command != "" || config.Root != "" || len(config.Args) != 0 {
		if config.Command == "" || config.Root == "" {
			flag.Usage()
			os.Exit(2)
		}
		language = &config
	}
	if flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}
	var debugger *delve.Config
	if dlv != "" || debugDir != "" || debugRoot != "" {
		cfg, err := delve.NewProject(dlv, debugDir, debugRoot)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		debugger = &cfg
	}
	if tags != "" {
		if gopls == "" && debugger == nil {
			flag.Usage()
			os.Exit(2)
		}
		setting, err := golang.BuildTags(tags)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if gopls != "" {
			language.Env = append(language.Env, setting)
		}
		if debugger != nil {
			debugger.Env = append(debugger.Env, setting)
		}
	}
	if err := studio.RunWithTools(flag.Arg(0), language, debugger, paths); err != nil {
		fmt.Fprintln(os.Stderr, err)
		app.ShowFatalError(studio.ProductName, err.Error())
		os.Exit(1)
	}
}
