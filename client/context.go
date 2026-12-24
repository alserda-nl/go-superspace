package client

import (
	"context"
	"errors"
	"fmt"
)

// endOf returns why ctx ended, nil while it has not: its cause, after ctx.Err() when the two
// differ, so that errors.Is finds both.
func endOf(ctx context.Context) error {
	err, cause := ctx.Err(), context.Cause(ctx)
	if err == nil || errors.Is(cause, err) {
		return cause
	}

	return fmt.Errorf("%w: %w", err, cause)
}

// withCause adds to err what it lacks of why ctx ended: Go fails a request whose context ended
// with the context's error over HTTP/2 and with the cause over HTTP/1, so one of them is lost.
func withCause(ctx context.Context, err error) error {
	ended, cause := ctx.Err(), context.Cause(ctx)
	if ended == nil {
		return err
	}

	switch hasEnd, hasCause := errors.Is(err, ended), errors.Is(err, cause); {
	case hasEnd && hasCause:
		return err
	case hasEnd:
		return fmt.Errorf("%w: %w", err, cause)
	case hasCause:
		return fmt.Errorf("%w: %w", ended, err)
	default:
		return fmt.Errorf("%w: %w", err, endOf(ctx))
	}
}
