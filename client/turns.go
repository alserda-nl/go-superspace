package client

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"
)

// turns lets the requests of a Client go. A request that got a 429 takes the turn and keeps it
// until the API answers it with something other than a 429; at most one other goes before it.
type turns struct {
	// line lets one request at a time wait for turn, so at most one goes before a refused request.
	line lock
	// turn is held while a refused request is waited out; any other takes and releases it to go.
	turn lock
	// kept says a request that got a 429 has the turn.
	kept atomic.Bool
	// refusals counts the tries in a row that got another 429; any other answer starts it again.
	refusals atomic.Int32
	// waited is how long those tries waited together, and last when the latest was refused; only
	// the holder of turn uses them.
	waited time.Duration
	last   time.Time
}

func newTurns() *turns {
	return &turns{line: newLock(), turn: newLock()}
}

// wait returns when the next request may go, or fails when ctx ends first.
func (t *turns) wait(ctx context.Context) error {
	if err := t.line.take(ctx); err != nil {
		return t.ended(err)
	}
	defer t.line.release()

	if err := t.turn.take(ctx); err != nil {
		return t.ended(err)
	}
	t.turn.release()

	return nil
}

// keep takes the turn for a request that got a 429 and returns what gives it back.
func (t *turns) keep(ctx context.Context) (func(), error) {
	if err := t.turn.take(ctx); err != nil {
		return nil, err
	}
	t.kept.Store(true)

	return func() {
		t.kept.Store(false)
		t.turn.release()
	}, nil
}

// refused counts a try that got another 429 after wait; the caller holds the turn.
func (t *turns) refused(wait time.Duration) {
	if t.refusals.Add(1) == 1 {
		t.waited = 0
	}

	t.waited += wait
	t.last = time.Now()
}

// resetRefusals starts the count again: the API answered something other than a 429.
func (t *turns) resetRefusals() {
	t.refusals.Store(0)
}

// soFar returns how many tries in a row were refused and how long they waited together; the caller
// holds the turn. The count starts again once the last of them is older than expiry.
func (t *turns) soFar(expiry time.Duration) (refused int, waited time.Duration) {
	if t.refusals.Load() > 0 && time.Since(t.last) > expiry {
		t.resetRefusals()
	}
	refused = int(t.refusals.Load())
	if refused == 0 {
		return 0, 0
	}

	return refused, t.waited
}

// ended is the error of a request whose context ended with cause before its turn came.
func (t *turns) ended(cause error) error {
	if t.kept.Load() {
		return fmt.Errorf("waiting for its turn while the API answers 429: %w", cause)
	}

	return fmt.Errorf("waiting for its turn: %w", cause)
}

// lock is a mutex whose wait can end with a context.
type lock chan struct{}

func newLock() lock {
	return make(lock, 1)
}

// take holds the lock once it is free, or returns why ctx ended when that comes first, as it
// does for a context that ended before.
func (l lock) take(ctx context.Context) error {
	if ctx.Err() != nil {
		return endOf(ctx)
	}

	select {
	case l <- struct{}{}:
		return nil
	case <-ctx.Done():
		return endOf(ctx)
	}
}

func (l lock) release() {
	<-l
}
