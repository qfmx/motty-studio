package workbench

import (
	"context"
	"time"
)

type windowJob[T any] struct {
	cancel context.CancelFunc
	done   <-chan T
}

func (j *windowJob[T]) stop() {
	if j.cancel != nil {
		j.cancel()
		*j = windowJob[T]{}
	}
}

func (j *windowJob[T]) poll() (T, bool) {
	select {
	case result := <-j.done:
		j.stop()
		return result, true
	default:
		var zero T
		return zero, false
	}
}

// A superseded job owns its old one-slot mailbox; slow/late responses cannot
// back up the window thread or overwrite the newest job's result.
func startWindowJob[T any](job *windowJob[T], wake func(), work func(context.Context) T) {
	startTimedJob(job, wake, 8*time.Second, work)
}

func startTimedJob[T any](job *windowJob[T], wake func(), timeout time.Duration, work func(context.Context) T) {
	job.stop()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	done := make(chan T, 1)
	*job = windowJob[T]{cancel, done}
	go func() {
		defer cancel()
		done <- work(ctx)
		wake()
	}()
}
