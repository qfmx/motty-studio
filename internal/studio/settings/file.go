package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// File keeps one ordered writer per independent preferences file. Only the
// window thread submits immutable snapshots. Close drains the last one.
type File[T interface{ Validate() error }] struct {
	path    string
	last    []byte
	queue   chan T
	flush   chan chan struct{}
	delay   time.Duration
	done    chan struct{}
	mu      sync.Mutex
	failure error
}

const maxBytes = 2 << 20

func read(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular settings file")
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if len(data) > maxBytes {
		return nil, errors.New("file too large")
	}
	return data, err
}

func Open[T interface{ Validate() error }](path string, fallback T, wake func()) (*File[T], T) {
	return OpenDebounced(path, fallback, wake, 0)
}

// OpenDebounced coalesces submissions without a timer or file I/O on the UI
// thread. Zero delay retains immediate writes for ordinary preferences.
func OpenDebounced[T interface{ Validate() error }](path string, fallback T, wake func(), delay time.Duration) (*File[T], T) {
	f := &File[T]{path: path, delay: delay}
	data, err := read(path)
	var value T
	if err == nil && data != nil {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&value)
		if err == nil && decoder.Decode(new(any)) != io.EOF {
			err = errors.New("unexpected trailing data")
		}
		if err == nil {
			err = value.Validate()
		}
	} else {
		value = fallback
	}
	if err != nil {
		f.failure = fmt.Errorf("%s preserved; changes are temporary: %w", filepath.Base(path), err)
		return f, fallback
	}
	f.last = data
	f.queue = make(chan T, 1)
	f.flush = make(chan chan struct{})
	f.done = make(chan struct{})
	go f.run(wake)
	return f, value
}

func (f *File[T]) run(wake func()) {
	defer close(f.done)
	var latest T
	var timer *time.Timer
	var due <-chan time.Time
	commit := func() {
		if due != nil {
			timer.Stop()
			due = nil
		}
		err := f.write(latest)
		f.mu.Lock()
		if err != nil {
			f.failure = fmt.Errorf("%s not saved: %w", filepath.Base(f.path), err)
		} else {
			f.failure = nil
		}
		f.mu.Unlock()
		if wake != nil {
			wake()
		}
	}
	for {
		select {
		case next, ok := <-f.queue:
			if !ok {
				if due != nil {
					commit()
				}
				return
			}
			latest = next
			if f.delay == 0 {
				commit()
				continue
			}
			if timer == nil {
				timer = time.NewTimer(f.delay)
			} else {
				timer.Reset(f.delay)
			}
			due = timer.C
		case ack := <-f.flush:
			// Save can replace a queued value, never this barrier. A select may
			// receive the barrier first even though a newer value is ready.
			select {
			case value, ok := <-f.queue:
				if ok {
					latest = value
					commit()
				} else if due != nil {
					commit()
				}
			default:
				if due != nil {
					commit()
				}
			}
			close(ack)
		case <-due:
			commit()
		}
	}
}

// Flush is a barrier for a workspace switch. The owner suspends submissions
// while a worker waits, and can still retry a failure before closing the file.
func (f *File[T]) Flush() error {
	if f != nil && f.done != nil {
		ack := make(chan struct{})
		select {
		case f.flush <- ack:
			<-ack
		case <-f.done:
		}
	}
	return f.Err()
}

func (f *File[T]) Err() error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failure
}

func (f *File[T]) Save(value T) {
	if f == nil || f.queue == nil {
		return
	}
	select {
	case <-f.queue:
	default:
	}
	f.queue <- value
}

func (f *File[T]) Close() {
	if f != nil && f.queue != nil {
		close(f.queue)
		<-f.done
		f.queue = nil
	}
}

func (f *File[T]) write(value T) error {
	if err := value.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > maxBytes {
		return errors.New("file too large")
	}
	if f.delay > 0 {
		// Serialize the compare-and-rename interval across Studio processes. A
		// competing writer fails visibly instead of winning a last-writer race.
		if err := os.MkdirAll(filepath.Dir(f.path), 0700); err != nil {
			return err
		}
		lock := f.path + ".lock"
		guard, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return fmt.Errorf("cannot lock settings for writing: %w", err)
		}
		defer os.Remove(lock)
		guard.Close()
	}
	if bytes.Equal(data, f.last) {
		return f.checkUnchanged()
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".studio-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if writeErr == nil && f.delay > 0 {
		writeErr = tmp.Sync()
	}
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		return err
	}
	if err := f.checkUnchanged(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), f.path); err != nil {
		return err
	}
	f.last = data
	return nil
}

func (f *File[T]) checkUnchanged() error {
	current, err := read(f.path)
	if err != nil {
		return err
	}
	if (current == nil) != (f.last == nil) || !bytes.Equal(current, f.last) {
		return errors.New("file changed outside Studio")
	}
	return nil
}
