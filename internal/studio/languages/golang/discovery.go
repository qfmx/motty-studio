package golang

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"motty/internal/studio/document"
	"motty/internal/studio/toolprocess"
)

type Tool struct{ Path, Source, Version, Problem string }
type Toolset struct {
	Tools map[string]Tool
	Env   []string
}

type Selection struct{ Path, Source string }

func outsideProject(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err != nil || !filepath.IsLocal(rel)
}

func allowedDir(root, path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	d, err := document.ResolveDirectory(path)
	if err != nil || !outsideProject(root, d) {
		return ""
	}
	return d
}

func executable(root, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("select an absolute executable path")
	}
	id, err := document.Identify(path)
	if err != nil {
		return "", err
	}
	if !outsideProject(root, id.Path) || !outsideProject(root, path) {
		return "", errors.New("project-local executable rejected")
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(id.Path), ".exe") {
		return "", errors.New("expected .exe")
	}
	return id.Path, nil
}

func candidate(root, name string, explicit Selection, dirs []Selection) Tool {
	if explicit.Path != "" {
		t := Tool{Path: explicit.Path, Source: explicit.Source}
		p, err := executable(root, t.Path)
		if err != nil {
			t.Problem = err.Error()
		} else {
			t.Path = p
		}
		return t
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir.Path) {
			continue
		}
		if p, err := executable(root, filepath.Join(dir.Path, name)); err == nil {
			return Tool{Path: p, Source: dir.Source}
		}
	}
	return Tool{Problem: "Not found — select a path"}
}

func probe(ctx context.Context, dir string, env []string, command string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p, err := toolprocess.Start(toolprocess.Config{Command: command, Dir: dir, Args: args, Env: env})
	if err != nil {
		return "", err
	}
	defer p.Close()
	stop := context.AfterFunc(ctx, func() { p.Close() })
	defer stop()
	data, err := io.ReadAll(io.LimitReader(p, 64<<10))
	if len(data) >= 64<<10 {
		return "", errors.New("tool output too large")
	}
	if err == nil {
		err = p.Wait()
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", errors.New("empty tool response")
	}
	return strings.TrimSpace(string(data)), nil
}

func Discover(ctx context.Context, root string, configured map[string]Selection, authorized bool) Toolset {
	result := Toolset{Tools: map[string]Tool{}}
	var dirs []Selection
	var path []string
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if d := allowedDir(root, p); d != "" {
			dirs = append(dirs, Selection{d, "PATH"})
			path = append(path, d)
		}
	}
	common := []Selection{{"/usr/local/go/bin", "Standard"}, {"/usr/local/bin", "Standard"}}
	if runtime.GOOS == "windows" {
		common = []Selection{{filepath.Join(os.Getenv("ProgramFiles"), "Go", "bin"), "Standard"}, {`C:\Go\bin`, "Standard"}}
	}
	dir := allowedDir(root, os.TempDir())
	if dir != "" && authorized {
		tmp, err := os.MkdirTemp(dir, "studio-probe-")
		if err == nil {
			dir = tmp
			defer os.Remove(dir)
		} else {
			dir = ""
		}
	}
	result.Env = []string{"GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off"}
	for _, key := range []string{"GOBIN", "GOPATH"} {
		if value := os.Getenv(key); value != "" {
			result.Env = append(result.Env, key+"="+value)
		}
	}
	for _, name := range []string{"go", "gopls", "dlv"} {
		t := candidate(root, name, configured[name], append(dirs, common...))
		if t.Problem == "" {
			switch {
			case !authorized:
				t.Problem = "Not probed · trust required"
			case dir == "":
				t.Problem = "No neutral working directory"
			default:
				if name == "go" {
					path = append([]string{filepath.Dir(t.Path)}, path...)
					result.Env = append(result.Env, "PATH="+strings.Join(path, string(os.PathListSeparator)))
				}
				v, err := probe(ctx, dir, append(result.Env, "GOWORK=off"), t.Path, "version")
				if err != nil {
					t.Problem = err.Error()
				} else {
					t.Version = strings.Join(strings.Fields(v), " ")
				}
				if name == "go" && err == nil {
					data, err := probe(ctx, dir, append(result.Env, "GOWORK=off"), t.Path, "env", "-json", "GOBIN", "GOPATH", "GOROOT")
					var vars struct{ GOBIN, GOPATH, GOROOT string }
					if err == nil {
						err = json.Unmarshal([]byte(data), &vars)
					}
					if err == nil && !filepath.IsAbs(vars.GOROOT) {
						err = errors.New("invalid GOROOT")
					}
					if err != nil {
						t.Problem = fmt.Sprintf("go env failed: %v", err)
					} else {
						dirs = append(dirs, Selection{vars.GOBIN, "GOBIN"})
						for _, p := range filepath.SplitList(vars.GOPATH) {
							dirs = append(dirs, Selection{filepath.Join(p, "bin"), "GOPATH"})
						}
						result.Env = append(result.Env, "GOROOT="+vars.GOROOT, "GOPATH="+vars.GOPATH)
					}
				}
			}
		}
		result.Tools[name] = t
	}
	return result
}
