package dap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

const (
	pageSize  = 32
	maxFrames = 256
)

// Next is the adapter offset, not necessarily the number of visible rows.
// Zero marks the last page. Truncated means a local safety limit was reached.
type Page[T any] struct {
	Items     []T
	Next      int
	Truncated bool
}

type Thread struct {
	ID   int
	Name string
}

type StackFrame struct {
	ID     int
	Name   string
	Line   int
	Source struct {
		Path            string
		Name            string
		SourceReference int
	}
}

// Reference is valid only within the stop that supplied it. Zero is a leaf.
type Reference struct {
	Ref     int `json:"variablesReference"`
	Named   int `json:"namedVariables"`
	Indexed int `json:"indexedVariables"`
}

type Scope struct {
	Name      string
	Expensive bool
	Reference
}

type Variable struct {
	ReadOnly         bool `json:"-"`
	PresentationHint struct{ Attributes []string }
	Name             string
	Type             string
	Value            string
	Reference
}

func (s *Session) inspectBody(ctx context.Context, stopID uint64, command string, args, result any) error {
	raw, err := s.Inspect(ctx, stopID, command, args)
	if err != nil {
		return err
	}
	if len(raw) > 4<<20 || json.Unmarshal(raw, result) != nil {
		return fmt.Errorf("invalid or oversized DAP %s response", command)
	}
	return nil
}

func limitedPage[T any](items []T, limit int) Page[T] {
	if len(items) > limit {
		return Page[T]{Items: append([]T(nil), items[:limit]...), Truncated: true}
	}
	return Page[T]{Items: items}
}

func (s *Session) Threads(ctx context.Context, stopID uint64) (Page[Thread], error) {
	var body struct{ Threads []Thread }
	if err := s.inspectBody(ctx, stopID, "threads", nil, &body); err != nil {
		return Page[Thread]{}, err
	}
	if body.Threads == nil {
		return Page[Thread]{}, errors.New("missing DAP threads")
	}
	page := limitedPage(body.Threads, 512)
	for i := range page.Items {
		t := &page.Items[i]
		if t.ID < 0 || t.Name == "" {
			return Page[Thread]{}, errors.New("invalid DAP thread")
		}
		t.Name = bounded(t.Name, 256)
	}
	return page, nil
}

func (s *Session) StackTrace(ctx context.Context, stopID uint64, thread, start int) (Page[StackFrame], error) {
	s.mu.RLock()
	paged := s.state.Capabilities.DelayedStackTrace
	s.mu.RUnlock()
	if thread < 0 || start < 0 || start >= maxFrames || start != 0 && !paged {
		return Page[StackFrame]{}, ErrState
	}
	args := map[string]int{"threadId": thread}
	limit := maxFrames
	if paged {
		limit = min(pageSize, maxFrames-start)
		args["startFrame"], args["levels"] = start, limit
	}
	var body struct {
		StackFrames []StackFrame
		TotalFrames int
	}
	if err := s.inspectBody(ctx, stopID, "stackTrace", args, &body); err != nil {
		return Page[StackFrame]{}, err
	}
	if body.StackFrames == nil || body.TotalFrames < 0 {
		return Page[StackFrame]{}, errors.New("invalid DAP stack trace")
	}
	page := limitedPage(body.StackFrames, limit)
	for i := range page.Items {
		frame := &page.Items[i]
		if frame.ID < 0 || frame.Name == "" || len(frame.Source.Path) > 32<<10 {
			return Page[StackFrame]{}, errors.New("invalid DAP stack frame")
		}
		frame.Name = bounded(frame.Name, 512)
		frame.Source.Name = bounded(frame.Source.Name, 256)
	}
	end := start + len(page.Items)
	if len(page.Items) > 0 && (body.TotalFrames > end || body.TotalFrames == 0 && paged && len(page.Items) == limit) {
		if paged && end < maxFrames && !page.Truncated {
			page.Next = end
		} else {
			page.Truncated = true
		}
	}
	return page, nil
}

func (s *Session) Scopes(ctx context.Context, stopID uint64, frameID int) (Page[Scope], error) {
	var body struct{ Scopes []Scope }
	if frameID < 0 {
		return Page[Scope]{}, ErrState
	}
	if err := s.inspectBody(ctx, stopID, "scopes", map[string]int{"frameId": frameID}, &body); err != nil {
		return Page[Scope]{}, err
	}
	if body.Scopes == nil {
		return Page[Scope]{}, errors.New("missing DAP scopes")
	}
	page := limitedPage(body.Scopes, 32)
	for i := range page.Items {
		scope := &page.Items[i]
		if scope.Name == "" || scope.Ref <= 0 || scope.Named < 0 || scope.Indexed < 0 {
			return Page[Scope]{}, errors.New("invalid DAP scope")
		}
		scope.Name = bounded(scope.Name, 256)
	}
	return page, nil
}

func (s *Session) Variables(ctx context.Context, stopID uint64, ref Reference, start int) (Page[Variable], error) {
	if ref.Ref <= 0 || ref.Named < 0 || ref.Indexed < 0 || start < 0 || start > 1<<20 {
		return Page[Variable]{}, ErrState
	}
	var page Page[Variable]
	load := func(filter string, offset, count int) error {
		args := map[string]any{"variablesReference": ref.Ref}
		if filter != "" {
			args["filter"], args["start"], args["count"] = filter, offset, count
		}
		var body struct{ Variables []Variable }
		if err := s.inspectBody(ctx, stopID, "variables", args, &body); err != nil {
			return err
		}
		if body.Variables == nil {
			return errors.New("missing DAP variables")
		}
		batch := limitedPage(body.Variables, 256)
		for i := range batch.Items {
			v := &batch.Items[i]
			if v.Ref < 0 || v.Named < 0 || v.Indexed < 0 {
				return errors.New("invalid DAP variable reference")
			}
			v.ReadOnly = len(v.Name) > 256 || slices.Contains(v.PresentationHint.Attributes, "readOnly") || slices.Contains(v.PresentationHint.Attributes, "constant")
			v.PresentationHint.Attributes = nil
			v.Name, v.Type = bounded(v.Name, 256), bounded(v.Type, 256)
			v.Value = bounded(v.Value, 2048)
		}
		page.Items = append(page.Items, batch.Items...)
		page.Truncated = page.Truncated || batch.Truncated
		return nil
	}
	// Delve's uncounted scopes and structs need an unfiltered request. Maps
	// may have both named metadata and two visible rows per indexed entry.
	if ref.Indexed == 0 && ref.Named <= pageSize {
		if start != 0 {
			return Page[Variable]{}, ErrState
		}
		err := load("", 0, 0)
		return page, err
	}
	if start < ref.Named {
		n := min(pageSize, ref.Named-start)
		if err := load("named", start, n); err != nil {
			return Page[Variable]{}, err
		}
		start += n
		if start < ref.Named {
			page.Next = start
			return page, nil
		}
	}
	if ref.Indexed > 0 {
		offset := start - ref.Named
		if offset >= ref.Indexed {
			return Page[Variable]{}, ErrState
		}
		n := min(pageSize, ref.Indexed-offset)
		if err := load("indexed", offset, n); err != nil {
			return Page[Variable]{}, err
		}
		if offset+n < ref.Indexed {
			page.Next = start + n
		}
	}
	return page, nil
}
