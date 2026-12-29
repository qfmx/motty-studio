package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"motty/internal/studio/toolprocess"
)

const (
	maxRestarts  = 2
	maxSyncQueue = 256 // extra lifecycle barriers beyond one snapshot per open file
	initTimeout  = 5 * time.Second
	writeTimeout = 3 * time.Second
	stopTimeout  = time.Second
)

var (
	ErrStale    = errors.New("LSP request belongs to a stale document")
	ErrNotReady = errors.New("LSP is not ready for this document")
)

// Config opts in one explicitly trusted local workspace and executable. Args
// are passed directly (no shell); Env adds tool-specific environment entries.
// A Service is one workspace/language session shared by its open files.
type Config struct {
	Command         string
	Args            []string
	Root            string
	DefinitionRoots []string // navigation only; not advertised or synchronized
	Env             []string
	Wake            func() // optional nonblocking notifier for status and diagnostics
}

// DocumentID is scoped to one Service. Instance changes when a file is reopened;
// Revision must advance for each new snapshot (including undo/redo).
type DocumentID struct {
	Path     string
	Instance uint64
	Revision uint64
}

type Document struct {
	DocumentID
	Language string
	Text     string
}

// Status is a value snapshot. Failure details contain no protocol bodies.
type Status struct {
	Phase     string
	Failure   string
	Restarts  int
	Documents int
}

type syncEvent struct {
	doc   Document
	save  bool
	close bool
}

type synchronized struct {
	id      DocumentID
	uri     string
	version int
}

// Result carries the source and connection identity needed when a worker
// hands a reply back to the window thread.
type Result struct {
	Document   DocumentID
	Generation uint64
	Encoding   Encoding
	Value      json.RawMessage
}

// Publication is the latest push diagnostic batch for a current document.
// Consumers still check Document and Generation when applying it to the UI.
type Publication struct {
	Sequence    uint64
	Document    DocumentID
	Generation  uint64
	Encoding    Encoding
	Diagnostics json.RawMessage
}

// Service owns a background process and a bounded, coalescing synchronization
// queue. Update, Saved, Status and Diagnostics never wait on process I/O.
type Service struct {
	config Config
	root   string
	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	done   chan struct{}

	mu          sync.Mutex
	changed     chan struct{}
	status      Status
	documents   map[string]*overlay
	focused     uint64
	syncing     bool
	pending     []syncEvent
	overflow    bool
	generation  uint64
	client      *client
	caps        capabilities
	publication uint64
}

// Start validates the selected workspace but only starts the process when a
// tracked local file is first opened. Call Close to shut down and reap it.
func Start(ctx context.Context, config Config) (*Service, error) {
	if !filepath.IsAbs(config.Command) || !filepath.IsAbs(config.Root) {
		return nil, errors.New("LSP requires absolute executable and workspace paths")
	}
	root, err := filepath.EvalSymlinks(config.Root)
	if err != nil {
		return nil, fmt.Errorf("resolve LSP workspace: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, errors.New("LSP workspace is not a directory")
	}
	config.DefinitionRoots = slices.Clone(config.DefinitionRoots)
	for i, dir := range config.DefinitionRoots {
		if !filepath.IsAbs(dir) {
			return nil, errors.New("LSP definition directories must be absolute")
		}
		canonical, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, fmt.Errorf("resolve LSP definition directory: %w", err)
		}
		if info, err := os.Stat(canonical); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("invalid LSP definition directory: %s", dir)
		}
		config.DefinitionRoots[i] = canonical
	}
	rootURI, err := FileURI(root)
	if err != nil {
		return nil, err
	}
	config.Root, config.Args, config.Env = root, slices.Clone(config.Args), slices.Clone(config.Env)
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{config: config, root: rootURI, ctx: ctx, cancel: cancel,
		wake: make(chan struct{}, 1), done: make(chan struct{}), changed: make(chan struct{}), status: Status{Phase: "Idle"}}
	s.documents = make(map[string]*overlay)
	go s.run()
	return s, nil
}

func (s *Service) Close() {
	s.cancel()
	<-s.done
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.status
	status.Documents = len(s.documents)
	return status
}

// ContainsPath is a lexical workspace check for an already canonical path.
func (s *Service) ContainsPath(path string) bool {
	return withinRoot(s.config.Root, path)
}

// CanOpenDefinition must not be used to authorize didOpen, edits or requests.
func (s *Service) CanOpenDefinition(path string) bool {
	if !strings.EqualFold(filepath.Ext(path), ".go") {
		return false
	}
	return s.ContainsPath(path) || slices.ContainsFunc(s.config.DefinitionRoots, func(root string) bool {
		return withinRoot(root, path)
	})
}

func withinRoot(root, path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// signal broadcasts a state change to waiting callers. Hold mu.
func (s *Service) signal() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// Call waits for the requested document version to be sent before marshaling
// params with the negotiated position encoding and dispatching the request.
// It must run off the UI thread. The result is rejected if the file changes,
// is replaced, or the connection restarts before delivery.
func (s *Service) Call(ctx context.Context, doc DocumentID, method string, params func(Encoding) any) (Result, error) {
	key := pathKey(doc.Path)
	for {
		s.mu.Lock()
		o := s.documents[key]
		if s.status.Phase == "Failed" || s.ctx.Err() != nil || (o != nil && s.client != nil && o.sent.id == doc && o.sent.uri == "") {
			s.mu.Unlock()
			return Result{}, ErrNotReady
		}
		if o == nil || o.doc.DocumentID != doc {
			s.mu.Unlock()
			return Result{}, ErrStale
		}
		c, generation, encoding := s.client, s.generation, s.caps.Encoding
		// B may request a symbol just added in A. Wait for all previously
		// submitted notifications, not just B's own didChange.
		if c != nil && o.sent.id == doc && !s.syncing && len(s.pending) == 0 && !s.overflow && c.err() == nil {
			docCtx := o.ctx
			s.mu.Unlock()
			requestCtx, cancel := context.WithCancel(ctx)
			stop := context.AfterFunc(docCtx, cancel)
			if docCtx.Err() != nil {
				stop()
				cancel()
				return Result{}, ErrStale
			}
			var body any
			if params != nil {
				body = params(encoding)
			}
			response, err := c.call(requestCtx, method, body)
			stop()
			cancel()
			s.mu.Lock()
			stale := docCtx.Err() != nil || generation != s.generation || c != s.client || c.err() != nil && err == nil
			s.mu.Unlock()
			if ctx.Err() != nil {
				return Result{}, ctx.Err()
			}
			if stale {
				return Result{}, ErrStale
			}
			if err != nil {
				return Result{}, err
			}
			return Result{doc, generation, encoding, response}, nil
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-s.ctx.Done():
			return Result{}, ErrNotReady
		}
	}
}

// HasConnection checks whether the originating process is still live.
func (s *Service) HasConnection(generation uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasConnection(generation)
}

func (s *Service) hasConnection(generation uint64) bool {
	return s.generation == generation && s.client != nil && s.client.err() == nil && !s.overflow && s.ctx.Err() == nil
}

// IsCurrent rechecks a reply/publication at the point of application.
func (s *Service) IsCurrent(doc DocumentID, generation uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.documents[pathKey(doc.Path)]
	return o != nil && o.doc.DocumentID == doc && s.hasConnection(generation)
}

// Diagnostics returns the newest live publication across the workspace.
func (s *Service) Diagnostics() (Publication, bool) { return s.DiagnosticsAfter(0) }

// DiagnosticsAfter is the workspace-wide latest value, not a stream. Use
// DiagnosticsFor to consume multiple documents independently.
func (s *Service) DiagnosticsAfter(sequence uint64) (Publication, bool) {
	s.mu.Lock()
	var latest Publication
	for _, o := range s.documents {
		if o.latest.Sequence > latest.Sequence {
			latest = o.latest
		}
	}
	valid := latest.Sequence > sequence && s.hasConnection(latest.Generation)
	s.mu.Unlock()
	if !valid {
		return Publication{}, false
	}
	latest.Diagnostics = slices.Clone(latest.Diagnostics)
	return latest, true
}

// DiagnosticsFor uses a per-document cursor: one URI must never consume or
// hide another URI's diagnostics when window invalidations are coalesced.
func (s *Service) DiagnosticsFor(doc DocumentID, after uint64) (Publication, bool) {
	s.mu.Lock()
	o := s.documents[pathKey(doc.Path)]
	if o == nil || o.latest.Document != doc || o.latest.Sequence <= after || !s.hasConnection(o.latest.Generation) {
		s.mu.Unlock()
		return Publication{}, false
	}
	p := o.latest
	s.mu.Unlock()
	p.Diagnostics = slices.Clone(p.Diagnostics)
	return p, true
}

func (s *Service) IsLatest(p Publication) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.documents[pathKey(p.Document.Path)]
	return o != nil && o.latest.Sequence == p.Sequence && o.doc.DocumentID == p.Document && s.hasConnection(p.Generation)
}

func (s *Service) onNotification(generation uint64, method string, params json.RawMessage) {
	if method != "textDocument/publishDiagnostics" {
		return
	}
	var note struct {
		URI         string          `json:"uri"`
		Version     *int            `json:"version"`
		Diagnostics json.RawMessage `json:"diagnostics"`
	}
	if json.Unmarshal(params, &note) != nil || len(note.Diagnostics) == 0 || note.Diagnostics[0] != '[' {
		return
	}
	path, err := FilePath(note.URI)
	if err != nil || len(note.Diagnostics) > 1<<20 {
		return
	}
	s.mu.Lock()
	o := s.documents[pathKey(path)]
	if o == nil || !s.hasConnection(generation) || o.advertised.id != o.doc.DocumentID || o.advertised.uri == "" || (note.Version != nil && *note.Version != o.advertised.version) {
		s.mu.Unlock()
		return
	}
	s.publication++
	o.latest = Publication{s.publication, o.doc.DocumentID, generation, s.caps.Encoding, note.Diagnostics}
	s.mu.Unlock()
	s.reportStatus()
}

func (s *Service) run() {
	defer func() {
		s.mu.Lock()
		if s.ctx.Err() != nil {
			s.status.Phase, s.status.Failure = "Stopped", ""
			s.pending = nil
			clear(s.documents)
		}
		s.mu.Unlock()
		close(s.done)
	}()
	for retries := 0; ; retries++ {
		for {
			s.mu.Lock()
			active := len(s.documents) > 0
			s.mu.Unlock()
			if s.ctx.Err() != nil {
				return
			}
			if active {
				break
			}
			select {
			case <-s.ctx.Done():
				return
			case <-s.wake:
			}
		}
		s.mu.Lock()
		s.status.Phase, s.status.Restarts = "Starting", retries
		s.generation++
		generation := s.generation
		s.mu.Unlock()
		s.reportStatus()
		err := s.runConnection(generation)
		s.mu.Lock()
		s.client, s.syncing = nil, false
		for _, o := range s.documents {
			o.latest, o.sent, o.advertised = Publication{}, synchronized{}, synchronized{}
		}
		if s.ctx.Err() != nil || retries >= maxRestarts {
			clear(s.documents)
		}
		clear(s.pending)
		s.pending, s.overflow = s.pending[:0], false
		s.status.Failure = ""
		switch {
		case s.ctx.Err() != nil:
			s.status.Phase = "Stopped"
		case retries >= maxRestarts:
			s.status.Phase, s.status.Failure = "Failed", err.Error()
		default:
			s.status.Phase, s.status.Failure = "Restarting", err.Error()
		}
		finished := s.status.Phase == "Stopped" || s.status.Phase == "Failed"
		s.signal()
		s.mu.Unlock()
		s.reportStatus()
		if finished {
			return
		}
		timer := time.NewTimer(time.Duration(retries+1) * 150 * time.Millisecond)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *Service) reportStatus() {
	if s.config.Wake != nil && s.ctx.Err() == nil {
		s.config.Wake()
	}
}

func (s *Service) runConnection(generation uint64) error {
	p, err := toolprocess.Start(toolprocess.Config{Command: s.config.Command, Args: s.config.Args, Dir: s.config.Root, Env: s.config.Env})
	if err != nil {
		return fmt.Errorf("start LSP: %w", err)
	}
	c := newClient(p, func(method string, params json.RawMessage) { s.onNotification(generation, method, params) })
	defer func() {
		c.close(ErrClosed)
		<-p.Done()
	}()
	ctx, cancel := context.WithTimeout(s.ctx, initTimeout)
	caps, err := initialize(ctx, c, s.root, filepath.Base(s.config.Root))
	cancel()
	if err != nil {
		// Keep tool-provided message bodies and environment details out of
		// Studio's state. The failure phase is enough to locate the boundary.
		return errors.New("LSP initialize failed")
	}
	s.mu.Lock()
	s.client, s.caps = c, caps
	s.replay()
	s.status.Phase, s.status.Failure = "Ready", ""
	s.signal()
	s.mu.Unlock()
	s.reportStatus()
	wire := wireSession{service: s, c: c, caps: caps, docs: make(map[string]wireDocument)}
	for {
		s.mu.Lock()
		if s.ctx.Err() != nil {
			// No more updates are accepted; flush barriers already accepted
			// (notably Save and Continue) within the same shutdown budget.
			queued := s.pending
			if s.overflow {
				queued = nil
			}
			s.mu.Unlock()
			wire.shutdown(p, queued)
			return s.ctx.Err()
		}
		if s.overflow {
			s.mu.Unlock()
			return errors.New("LSP synchronization backlog; reopening latest snapshot")
		}
		if len(s.pending) > 0 {
			event := s.pending[0]
			s.pending[0] = syncEvent{}
			s.pending = s.pending[1:]
			s.syncing = true
			s.mu.Unlock()
			// Finish a notification already in flight (bounded by writeTimeout)
			// so graceful shutdown can continue without retrying a partial frame.
			ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
			err := wire.apply(ctx, event)
			cancel()
			if err != nil {
				return fmt.Errorf("synchronize LSP document: %w", err)
			}
			s.mu.Lock()
			s.syncing = false
			s.signal()
			s.mu.Unlock()
			continue
		}
		s.mu.Unlock()
		select {
		case <-s.ctx.Done():
		case <-s.wake:
		case <-c.done:
			return c.err()
		case <-p.Done():
			if err := p.Wait(); err != nil {
				return fmt.Errorf("LSP process exited: %w", err)
			}
			return errors.New("LSP process exited")
		}
	}
}

func checkText(text string) error {
	if !utf8.ValidString(text) {
		return errors.New("LSP document is not UTF-8")
	}
	return nil
}
