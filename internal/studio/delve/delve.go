// Package delve launches a local Go package with an explicitly selected Delve.
package delve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"motty/internal/studio/dap"
	"motty/internal/studio/document"
	"motty/internal/studio/toolprocess"
)

const TestedVersion = "1.28.0"

type Config struct {
	Command   string
	Dir       string // main package and working directory
	Root      string // optional trusted source tree, independent of LSP trust
	Env       []string
	Args      []string
	StdinFrom string
}

func New(command, dir string) (Config, error) {
	return NewProject(command, dir, "")
}

func NewProject(command, dir, root string) (Config, error) {
	if !filepath.IsAbs(command) || !filepath.IsAbs(dir) {
		return Config{}, errors.New("Delve requires absolute -dlv and -debug-dir paths")
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Config{}, err
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return Config{}, fmt.Errorf("invalid Go package directory: %s", dir)
	}
	if root != "" {
		if !filepath.IsAbs(root) {
			return Config{}, errors.New("-debug-root must be absolute")
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return Config{}, err
		}
		if rel, err := filepath.Rel(root, dir); err != nil || !filepath.IsLocal(rel) {
			return Config{}, errors.New("-debug-dir must be inside -debug-root")
		}
	}
	return Config{Command: command, Dir: dir, Root: root}, nil
}

// CanDebug runs on the window thread with a canonical document path. Start
// rechecks the disk identity and both resolved paths before launching.
func (c Config) CanDebug(path string) bool {
	if !filepath.IsAbs(path) || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
		return false
	}
	if c.Root == "" {
		rel, err := filepath.Rel(c.Dir, filepath.Dir(path))
		return err == nil && rel == "."
	}
	rel, err := filepath.Rel(c.Root, path)
	return err == nil && filepath.IsLocal(rel)
}

// Source is a detached set for one saved file. An empty set clears an
// existing source and needs no file contents, even if the file disappeared.
type Source struct {
	dap.SourceBreakpoints
	Stamp document.Stamp
}

func (c Config) CheckSource(s Source) error {
	if !c.CanDebug(s.Path) {
		return errors.New("outside the trusted Go source scope")
	}
	if len(s.Points) == 0 {
		return nil
	}
	if err := s.Stamp.Check(s.Path); err != nil {
		return err
	}
	for _, point := range s.Points {
		if point.Line < 1 || point.Line > s.Stamp.Lines() {
			return errors.New("breakpoint outside source")
		}
	}
	return nil
}

// InvalidSources is returned before starting Delve, so the user can decide
// whether to skip stale or out-of-scope breakpoints for this session.
type InvalidSources map[string]string

func (e InvalidSources) Error() string {
	return fmt.Sprintf("Review breakpoints in %d file(s) before starting.", len(e))
}

func (c Config) checkedSources(ctx context.Context, file document.Version, sources []Source) ([]dap.SourceBreakpoints, error) {
	resolved, err := NewProject(c.Command, c.Dir, c.Root)
	if err != nil {
		return nil, err
	}
	if resolved.Dir != c.Dir || resolved.Root != c.Root {
		return nil, errors.New("debug paths changed since configuration")
	}
	if err := file.Check(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	invalid := InvalidSources{}
	sets := make([]dap.SourceBreakpoints, 0, len(sources))
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := c.CheckSource(source); err != nil {
			invalid[source.Path] = err.Error()
			continue
		}
		sets = append(sets, source.SourceBreakpoints)
	}
	if len(invalid) > 0 {
		return nil, invalid
	}
	return sets, nil
}

// Start runs off the window thread. The context owns both the initial dial-in
// and the session, including a cancellation during the Go build.
func (c Config) Start(ctx context.Context, file document.Version, sources []Source, wake func()) (*dap.Session, error) {
	if !c.CanDebug(file.Path()) {
		return nil, errors.New("open a Go source in the trusted debug source tree")
	}
	sets, err := c.checkedSources(ctx, file, sources)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "motty-studio-dlv-*")
	if err != nil {
		return nil, err
	}
	args, err := json.Marshal(map[string]any{
		"mode": "debug", "program": ".", "cwd": c.Dir, "outputMode": "remote",
		"output": filepath.Join(dir, "debug"), "buildFlags": "-buildvcs=false",
		"args": c.Args, "stdinFrom": c.StdinFrom,
	})
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	// A canceled Go build may leave its working directory behind.
	c.Env = append([]string{"GOTMPDIR=" + dir}, c.Env...)
	stream, err := c.connect(ctx)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	stream.dir = dir
	session, err := dap.Start(ctx, stream, dap.Config{
		AdapterID: "go", Mode: dap.Launch, Arguments: args, Wake: wake,
		Breakpoints:  sets,
		StartTimeout: 5 * time.Minute, StopTimeout: 2 * time.Second, AbortPendingLaunch: true,
	})
	if err != nil {
		stream.Close()
	}
	return session, err
}

type transport struct {
	net.Conn
	process  *toolprocess.Process
	attached bool
	dir      string
}

func (c Config) connect(ctx context.Context) (*transport, error) {
	// Delve dials back once. No debugger command socket is exposed and no
	// port needs to be reserved, released and rebound by another process.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	process, err := toolprocess.Start(toolprocess.Config{
		Command: c.Command, Dir: c.Dir, Args: []string{"dap", "--client-addr=" + listener.Addr().String()},
		Env: append(c.Env, "GOENV=off", "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOVCS=*:off"),
	})
	if err != nil {
		return nil, fmt.Errorf("start Delve: %w", err)
	}
	go io.Copy(io.Discard, process)
	dial, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	go func() {
		select {
		case <-process.Done():
		case <-dial.Done():
		}
		listener.Close()
	}()
	conn, err := listener.Accept()
	if err != nil {
		process.Close()
		if dial.Err() != nil {
			return nil, fmt.Errorf("waiting for Delve: %w", dial.Err())
		}
		return nil, fmt.Errorf("Delve exited before connecting: %v", process.Wait())
	}
	return &transport{Conn: conn, process: process}, nil
}

func (t *transport) Close() error {
	err := t.Conn.Close()
	if t.attached {
		// Closing the job prematurely can kill a debuggee outside our tree.
		// EOF asks Delve to leave. Only dispose its handles after natural exit.
		select {
		case <-t.process.Done():
			return errors.Join(err, t.process.Close())
		case <-time.After(5 * time.Second):
			go func() { <-t.process.Done(); t.process.Close() }()
			return errors.Join(err, errors.New("Delve did not exit; detach status unknown"))
		}
	}
	// Let dlv finish its disconnect handler and remove the binary. A hung
	// adapter or compiler is still owned by the job/process group.
	select {
	case <-t.process.Done():
	case <-time.After(300 * time.Millisecond):
	}
	t.process.Close()
	return errors.Join(err, os.RemoveAll(t.dir))
}
