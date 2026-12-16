package gwanrt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAsyncAndAwait(t *testing.T) {
	ctx := context.Background()
	f0 := Async0(ctx, func() (int, error) { return 42, nil })
	f1 := Async1(ctx, func(s string) (int, error) { return len(s), nil }, "gwan")
	f2 := Async2(ctx, func(a, b int) (int, error) { return a + b, nil }, 10, 20)

	v0, err := f0.Await(ctx)
	if err != nil || v0 != 42 {
		t.Fatalf("Async0 got (%v, %v)", v0, err)
	}
	v1, err := f1.Await(ctx)
	if err != nil || v1 != 4 {
		t.Fatalf("Async1 got (%v, %v)", v1, err)
	}
	v2, err := f2.Await(ctx)
	if err != nil || v2 != 30 {
		t.Fatalf("Async2 got (%v, %v)", v2, err)
	}
}

func TestGroupSuccessAndCancellation(t *testing.T) {
	ctx := context.Background()
	g := NewGroup(ctx)
	s1 := Group1(g, func(n int) (int, error) { return n * 2, nil }, 5)
	s2 := Group2(g, func(a, b string) (string, error) { return a + b, nil }, "gw", "an")
	if err := g.Wait(); err != nil {
		t.Fatalf("unexpected group error: %v", err)
	}
	if s1.Val() != 10 || s2.Val() != "gwan" {
		t.Fatalf("unexpected slot values: %d %q", s1.Val(), s2.Val())
	}

	// Error cancellation
	wantErr := errors.New("boom")
	g2 := NewGroup(ctx)
	var cancelled atomic.Bool
	Group1(g2, func(c context.Context) (int, error) {
		<-c.Done()
		cancelled.Store(true)
		return 0, c.Err()
	}, g2.Ctx())
	Group0(g2, func() (int, error) {
		time.Sleep(10 * time.Millisecond)
		return 0, wantErr
	})
	err := g2.Wait()
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	if !cancelled.Load() {
		t.Fatal("expected sibling task context to be cancelled")
	}
}

func TestSliceHelpers(t *testing.T) {
	if got := Coalesce(0, 20); got != 20 {
		t.Fatalf("Coalesce(0, 20) = %d", got)
	}
	if got := Coalesce("ok", "fallback"); got != "ok" {
		t.Fatalf("Coalesce(ok, fallback) = %q", got)
	}

	nums := []int{1, 2, 3, 4}
	evens := Filter(nums, func(n int) bool { return n%2 == 0 })
	if len(evens) != 2 || evens[0] != 2 || evens[1] != 4 {
		t.Fatalf("Filter got %v", evens)
	}
	doubled := Map(evens, func(n int) int { return n * 10 })
	if len(doubled) != 2 || doubled[0] != 20 || doubled[1] != 40 {
		t.Fatalf("Map got %v", doubled)
	}
	sum := Reduce(doubled, 0, func(acc, n int) int { return acc + n })
	if sum != 60 {
		t.Fatalf("Reduce got %d", sum)
	}
}

func TestDomainErrorAndHTTP(t *testing.T) {
	de := NewDomainError("ErrNotFound", "item missing", http.StatusNotFound)
	if HTTPStatusOf(de) != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", HTTPStatusOf(de))
	}
	rec := httptest.NewRecorder()
	WriteError(rec, de)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected HTTP 404, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "ErrNotFound") {
		t.Fatalf("expected ErrNotFound in body: %s", rec.Body.String())
	}
}

func TestRetryAndTrace(t *testing.T) {
	ctx := context.Background()
	var calls int
	err := Retry(ctx, 3, func(ctx context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("transient")
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("Retry got calls=%d err=%v", calls, err)
	}

	if err := Trace(ctx, "test.span", func(ctx context.Context) error { return nil }); err != nil {
		t.Fatalf("Trace unexpected error: %v", err)
	}
}
