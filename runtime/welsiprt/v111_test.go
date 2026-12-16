package welsiprt

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
)

type customRetryErr struct {
	msg       string
	retryable bool
}

func (e customRetryErr) Error() string   { return e.msg }
func (e customRetryErr) Retryable() bool { return e.retryable }

func TestAfterCommitHooks(t *testing.T) {
	// Outside tx: executes immediately
	called := 0
	if err := AfterCommit(context.Background(), func(_ context.Context) error {
		called++
		return nil
	}); err != nil || called != 1 {
		t.Fatalf("outside tx AfterCommit = (%d, %v), want (1, nil)", called, err)
	}

	// Inside tx scope: queued until Run, supports Mark/Truncate on savepoint rollback
	ctx, scope := WithTxHookScope(context.Background())
	var ran []string
	_ = AfterCommit(ctx, func(_ context.Context) error {
		ran = append(ran, "outer")
		return nil
	})
	mark := scope.Mark()
	_ = AfterCommit(ctx, func(_ context.Context) error {
		ran = append(ran, "nested_rolled_back")
		return nil
	})
	scope.Truncate(mark)
	_ = AfterCommit(ctx, func(_ context.Context) error {
		ran = append(ran, "after_recover")
		return nil
	})
	if len(ran) != 0 {
		t.Fatalf("hooks must not run before commit, got %v", ran)
	}
	if err := scope.Run(ctx); err != nil {
		t.Fatalf("scope.Run error: %v", err)
	}
	if len(ran) != 2 || ran[0] != "outer" || ran[1] != "after_recover" {
		t.Fatalf("unexpected executed hooks: %v", ran)
	}
}

func TestRetrySkipsNonRetryableErrors(t *testing.T) {
	ctx := context.Background()

	// ValidationError -> 1 attempt (not retried)
	var valCalls atomic.Int32
	valErr := Retry(ctx, 4, func(_ context.Context) error {
		valCalls.Add(1)
		return NewValidationError("email", "bad")
	})
	if valErr == nil || valCalls.Load() != 1 {
		t.Fatalf("ValidationError calls=%d err=%v, want 1", valCalls.Load(), valErr)
	}

	// 400 / 404 DomainError -> 1 attempt
	var badReqCalls atomic.Int32
	_ = Retry(ctx, 4, func(_ context.Context) error {
		badReqCalls.Add(1)
		return ErrNotFound
	})
	if badReqCalls.Load() != 1 {
		t.Fatalf("404 DomainError calls=%d, want 1", badReqCalls.Load())
	}

	// 409 Conflict DomainError -> retried
	var conflictCalls atomic.Int32
	conflictErr := NewDomainError("CONFLICT", "retry me", http.StatusConflict)
	err := Retry(ctx, 3, func(_ context.Context) error {
		if conflictCalls.Add(1) < 3 {
			return conflictErr
		}
		return nil
	})
	if err != nil || conflictCalls.Load() != 3 {
		t.Fatalf("409 DomainError should retry to success, calls=%d err=%v", conflictCalls.Load(), err)
	}

	// Custom RetryableError(false) -> 1 attempt; RetryableError(true) -> retried
	var customNo atomic.Int32
	_ = Retry(ctx, 4, func(_ context.Context) error {
		customNo.Add(1)
		return customRetryErr{msg: "permanent", retryable: false}
	})
	if customNo.Load() != 1 {
		t.Fatalf("custom non-retryable calls=%d, want 1", customNo.Load())
	}

	var transient atomic.Int32
	err = Retry(ctx, 3, func(_ context.Context) error {
		if transient.Add(1) < 2 {
			return errors.New("temporary io error")
		}
		return nil
	})
	if err != nil || transient.Load() != 2 {
		t.Fatalf("generic transient error calls=%d err=%v, want 2/nil", transient.Load(), err)
	}
}
