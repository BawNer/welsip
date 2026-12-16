package welsiprt

import (
	"context"
	"log/slog"
	"time"
)

// TxManager executes a function inside a transactional boundary.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(context.Context) error) error
}

// NoopTxManager is the default TxManager when no database plugin overrides it.
type NoopTxManager struct{}

// WithinTx executes fn directly with ctx.
func (NoopTxManager) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

// Trace executes fn and records span timing cleanly via slog.
func Trace(ctx context.Context, name string, fn func(context.Context) error) error {
	start := time.Now()
	err := fn(ctx)
	dur := time.Since(start)
	if err != nil {
		slog.Debug("welsip.trace", "span", name, "duration_ms", dur.Milliseconds(), "err", err)
	} else {
		slog.Debug("welsip.trace", "span", name, "duration_ms", dur.Milliseconds())
	}
	return err
}

// Retry executes fn up to attempts times with brief exponential backoff unless ctx is cancelled.
func Retry(ctx context.Context, attempts int, fn func(context.Context) error) error {
	if attempts < 1 {
		attempts = 1
	}
	var err error
	backoff := 10 * time.Millisecond
	for i := 0; i < attempts; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = fn(ctx)
		if err == nil {
			return nil
		}
		if i+1 < attempts {
			t := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
			backoff *= 2
		}
	}
	return err
}
