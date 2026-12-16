package welsiprt

import (
	"context"
	"sync"
)

// Future represents an asynchronous computation yielding (T, error).
type Future[T any] struct {
	ch   chan struct{}
	val  T
	err  error
	once sync.Once
}

func newFuture[T any]() *Future[T] {
	return &Future[T]{ch: make(chan struct{})}
}

func (f *Future[T]) resolve(val T, err error) {
	f.once.Do(func() {
		f.val = val
		f.err = err
		close(f.ch)
	})
}

// Await blocks until the future completes or ctx is cancelled.
func (f *Future[T]) Await(ctx context.Context) (T, error) {
	select {
	case <-f.ch:
		return f.val, f.err
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

// Async0 runs a zero-argument function asynchronously.
func Async0[R any](ctx context.Context, fn func() (R, error)) *Future[R] {
	f := newFuture[R]()
	go func() {
		defer recoverFuture(f)
		v, err := fn()
		f.resolve(v, err)
	}()
	return f
}

// Async1 runs a 1-argument function asynchronously.
func Async1[A1, R any](ctx context.Context, fn func(A1) (R, error), a1 A1) *Future[R] {
	f := newFuture[R]()
	go func() {
		defer recoverFuture(f)
		v, err := fn(a1)
		f.resolve(v, err)
	}()
	return f
}

// Async2 runs a 2-argument function asynchronously.
func Async2[A1, A2, R any](ctx context.Context, fn func(A1, A2) (R, error), a1 A1, a2 A2) *Future[R] {
	f := newFuture[R]()
	go func() {
		defer recoverFuture(f)
		v, err := fn(a1, a2)
		f.resolve(v, err)
	}()
	return f
}

// Async3 runs a 3-argument function asynchronously.
func Async3[A1, A2, A3, R any](ctx context.Context, fn func(A1, A2, A3) (R, error), a1 A1, a2 A2, a3 A3) *Future[R] {
	f := newFuture[R]()
	go func() {
		defer recoverFuture(f)
		v, err := fn(a1, a2, a3)
		f.resolve(v, err)
	}()
	return f
}

// Async4 runs a 4-argument function asynchronously.
func Async4[A1, A2, A3, A4, R any](ctx context.Context, fn func(A1, A2, A3, A4) (R, error), a1 A1, a2 A2, a3 A3, a4 A4) *Future[R] {
	f := newFuture[R]()
	go func() {
		defer recoverFuture(f)
		v, err := fn(a1, a2, a3, a4)
		f.resolve(v, err)
	}()
	return f
}

func recoverFuture[T any](f *Future[T]) {
	if r := recover(); r != nil {
		var zero T
		if err, ok := r.(error); ok {
			f.resolve(zero, err)
		} else {
			f.resolve(zero, &PanicError{Value: r})
		}
	}
}

// PanicError wraps a recovered panic value inside an async goroutine.
type PanicError struct {
	Value any
}

func (e *PanicError) Error() string {
	return "welsiprt: panic in async task"
}

// Group runs concurrent subtasks and cancels the shared context on the first error.
type Group struct {
	ctx     context.Context
	cancel  context.CancelCauseFunc
	wg      sync.WaitGroup
	errOnce sync.Once
	err     error
}

// NewGroup creates a new cancellation-propagating task group.
func NewGroup(ctx context.Context) *Group {
	c, cancel := context.WithCancelCause(ctx)
	return &Group{ctx: c, cancel: cancel}
}

// Ctx returns the group's context, which is cancelled on the first error or Wait completion.
func (g *Group) Ctx() context.Context {
	return g.ctx
}

// Go schedules fn inside the group.
func (g *Group) Go(fn func() error) {
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		if err := fn(); err != nil {
			g.errOnce.Do(func() {
				g.err = err
				g.cancel(err)
			})
		}
	}()
}

// Wait waits for all scheduled functions and returns the first non-nil error.
func (g *Group) Wait() error {
	g.wg.Wait()
	g.cancel(g.err)
	return g.err
}

// Slot holds the typed result of a task executed inside a Group.
type Slot[R any] struct {
	val R
}

// Val returns the result stored in the slot after Group.Wait succeeds.
func (s *Slot[R]) Val() R {
	return s.val
}

// Group0 runs a 0-arg function in g and returns its typed result Slot.
func Group0[R any](g *Group, fn func() (R, error)) *Slot[R] {
	s := &Slot[R]{}
	g.Go(func() error {
		v, err := fn()
		if err != nil {
			return err
		}
		s.val = v
		return nil
	})
	return s
}

// Group1 runs a 1-arg function in g and returns its typed result Slot.
func Group1[A1, R any](g *Group, fn func(A1) (R, error), a1 A1) *Slot[R] {
	s := &Slot[R]{}
	g.Go(func() error {
		v, err := fn(a1)
		if err != nil {
			return err
		}
		s.val = v
		return nil
	})
	return s
}

// Group2 runs a 2-arg function in g and returns its typed result Slot.
func Group2[A1, A2, R any](g *Group, fn func(A1, A2) (R, error), a1 A1, a2 A2) *Slot[R] {
	s := &Slot[R]{}
	g.Go(func() error {
		v, err := fn(a1, a2)
		if err != nil {
			return err
		}
		s.val = v
		return nil
	})
	return s
}

// Group3 runs a 3-arg function in g and returns its typed result Slot.
func Group3[A1, A2, A3, R any](g *Group, fn func(A1, A2, A3) (R, error), a1 A1, a2 A2, a3 A3) *Slot[R] {
	s := &Slot[R]{}
	g.Go(func() error {
		v, err := fn(a1, a2, a3)
		if err != nil {
			return err
		}
		s.val = v
		return nil
	})
	return s
}

// Group4 runs a 4-arg function in g and returns its typed result Slot.
func Group4[A1, A2, A3, A4, R any](g *Group, fn func(A1, A2, A3, A4) (R, error), a1 A1, a2 A2, a3 A3, a4 A4) *Slot[R] {
	s := &Slot[R]{}
	g.Go(func() error {
		v, err := fn(a1, a2, a3, a4)
		if err != nil {
			return err
		}
		s.val = v
		return nil
	})
	return s
}
