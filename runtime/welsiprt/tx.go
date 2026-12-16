package welsiprt

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// IsolationLevel configures database transaction isolation without importing database/sql.
type IsolationLevel int

const (
	IsolationDefault IsolationLevel = iota
	IsolationReadUncommitted
	IsolationReadCommitted
	IsolationWriteCommitted
	IsolationRepeatableRead
	IsolationSnapshot
	IsolationSerializable
	IsolationLinearizable
)

// TxOptions configures isolation and read-only mode for TxOptionsManager implementations.
type TxOptions struct {
	Isolation IsolationLevel
	ReadOnly  bool
}

// TxManager executes a function inside a transactional boundary.
type TxManager interface {
	WithinTx(ctx context.Context, fn func(context.Context) error) error
}

// TxOptionsManager is an optional extension of TxManager supporting isolation and read-only options.
type TxOptionsManager interface {
	TxManager
	WithinTxOptions(ctx context.Context, opts TxOptions, fn func(context.Context) error) error
}

type txHookScopeKey struct{}

// TxHookScope collects post-commit callbacks during an active transaction.
type TxHookScope struct {
	mu    sync.Mutex
	hooks []func(context.Context) error
}

// WithTxHookScope attaches a fresh TxHookScope to ctx.
func WithTxHookScope(ctx context.Context) (context.Context, *TxHookScope) {
	scope := &TxHookScope{}
	return context.WithValue(ctx, txHookScopeKey{}, scope), scope
}

// TxHookScopeFromCtx returns the active TxHookScope from ctx, or nil if outside a transaction.
func TxHookScopeFromCtx(ctx context.Context) *TxHookScope {
	if ctx == nil {
		return nil
	}
	scope, _ := ctx.Value(txHookScopeKey{}).(*TxHookScope)
	return scope
}

// AfterCommit registers fn to run after the surrounding transaction commits.
// Outside a transaction, fn executes synchronously with ctx right away.
func AfterCommit(ctx context.Context, fn func(context.Context) error) error {
	if fn == nil {
		return nil
	}
	if scope := TxHookScopeFromCtx(ctx); scope != nil {
		scope.mu.Lock()
		scope.hooks = append(scope.hooks, fn)
		scope.mu.Unlock()
		return nil
	}
	return fn(ctx)
}

// Mark returns a snapshot index for nested savepoint rollback.
func (s *TxHookScope) Mark() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.hooks)
}

// Truncate discards hooks registered after mark (used when a nested savepoint rolls back).
func (s *TxHookScope) Truncate(mark int) {
	if s == nil || mark < 0 {
		return
	}
	s.mu.Lock()
	if mark < len(s.hooks) {
		s.hooks = s.hooks[:mark]
	}
	s.mu.Unlock()
}

// Run drains and executes all queued post-commit callbacks sequentially, joining any errors.
func (s *TxHookScope) Run(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	hooks := s.hooks
	s.hooks = nil
	s.mu.Unlock()

	var errs []error
	for _, fn := range hooks {
		if fn != nil {
			if err := fn(ctx); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// RetryableError lets domain/infra errors declare explicitly whether Retry may re-attempt them.
type RetryableError interface {
	Retryable() bool
}

// IsRetryable reports whether err is safe for automatic retry backoff.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var re RetryableError
	if errors.As(err, &re) {
		return re.Retryable()
	}
	var ve *ValidationError
	if errors.As(err, &ve) {
		return false
	}
	var de *DomainError
	if errors.As(err, &de) {
		if de.HTTPStatus >= 400 && de.HTTPStatus < 500 &&
			de.HTTPStatus != 408 && de.HTTPStatus != 409 && de.HTTPStatus != 429 {
			return false
		}
	}
	return true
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

// Retry executes fn up to attempts times with brief exponential backoff unless ctx is cancelled or !IsRetryable(err).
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
		if !IsRetryable(err) {
			return err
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
