// Package workspace owns Studio's single local project root and its lifetime.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"motty/internal/studio/document"
)

// Root is a validated directory, not just a display name or a path prefix.
type Root struct {
	path string
	info os.FileInfo
}

func (r Root) Path() string { return r.path }
func (r Root) Name() string { return filepath.Base(r.path) }
func (r Root) Same(other Root) bool {
	return r.path == other.path && r.info != nil && other.info != nil && os.SameFile(r.info, other.info)
}

// Inspect checks list access, including for empty directories, without walking
// the tree or loading anything supplied by the project. Run off the UI thread.
func Inspect(ctx context.Context, path string) (Root, error) {
	if path == "" {
		return Root{}, errors.New("no folder selected")
	}
	if err := ctx.Err(); err != nil {
		return Root{}, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Root{}, err
	}
	// Opening a non-directory directly can block on a named pipe.
	target, err := os.Stat(abs)
	if err != nil {
		return Root{}, err
	}
	if !target.IsDir() {
		return Root{}, fmt.Errorf("not a directory: %s", abs)
	}
	resolved, err := document.ResolveDirectory(abs)
	if err != nil {
		return Root{}, err
	}
	if err := ctx.Err(); err != nil {
		return Root{}, err
	}
	dir, err := os.Open(resolved)
	if err != nil {
		return Root{}, err
	}
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil {
		return Root{}, err
	}
	if !os.SameFile(target, info) {
		return Root{}, fmt.Errorf("directory changed while opening: %s", resolved)
	}
	if _, err := dir.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return Root{}, err
	}
	if err := ctx.Err(); err != nil {
		return Root{}, err
	}
	return Root{path: resolved, info: info}, nil
}

// Each session pointer is a fresh generation, even for a reopened path.
// Trust is deliberately scoped to this instance and never inherited.
type Session struct {
	root    Root
	trusted bool
	ctx     context.Context
	cancel  context.CancelFunc
	jobs    sync.WaitGroup
}

func New(root Root, trusted bool) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	return &Session{root: root, trusted: trusted, ctx: ctx, cancel: cancel}
}

func (s *Session) Root() Root    { return s.root }
func (s *Session) Trusted() bool { return s.trusted && s.root.info != nil && s.ctx.Err() == nil }

// StartTool is called on the window thread, before handing the session to
// Close. The caller supplies an explicitly requested action, never a startup hook.
func (s *Session) StartTool(run func(context.Context)) bool {
	if !s.Trusted() {
		return false
	}
	s.jobs.Go(func() { run(s.ctx) })
	return true
}

// Close runs off the window thread after detaching the session, or at exit.
func (s *Session) Close() {
	s.cancel()
	s.jobs.Wait()
}
