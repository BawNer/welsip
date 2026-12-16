package welsiprt

import (
	"context"
	"log/slog"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

// OverflowPolicy controls what BackgroundPool.Submit does when its queue is full.
type OverflowPolicy int

const (
	// OverflowDrop drops the task immediately and increments the dropped counter/log warning.
	OverflowDrop OverflowPolicy = iota
	// OverflowBlock blocks until queue space frees up, ctx is canceled, or Shutdown starts.
	OverflowBlock
	// OverflowInline executes the task synchronously in the caller goroutine when the queue is full.
	OverflowInline
)

// BackgroundPoolConfig configures a bounded BackgroundPool for post-response and async subscriber work.
type BackgroundPoolConfig struct {
	Workers     int
	QueueSize   int
	TaskTimeout time.Duration
	Overflow    OverflowPolicy
}

type bgTask struct {
	ctx  context.Context
	name string
	fn   func(context.Context) error
}

// BackgroundPool executes post-response hooks and async tasks safely in bounded worker goroutines
// with panic recovery, context.WithoutCancel isolation, per-task timeouts, and graceful shutdown drain.
type BackgroundPool struct {
	workers     int
	queueSize   int
	taskTimeout time.Duration
	overflow    OverflowPolicy

	initOnce sync.Once
	jobs     chan bgTask
	stopCh   chan struct{}

	mu     sync.RWMutex
	closed bool
	wg     sync.WaitGroup
}

var (
	defaultBGPoolOnce sync.Once
	defaultBGPool     *BackgroundPool
)

// DefaultBackgroundPool returns the process-wide lazy BackgroundPool.
func DefaultBackgroundPool() *BackgroundPool {
	defaultBGPoolOnce.Do(func() {
		defaultBGPool = NewBackgroundPool(BackgroundPoolConfig{})
	})
	return defaultBGPool
}

// NewBackgroundPool constructs a bounded BackgroundPool with sensible defaults.
func NewBackgroundPool(cfg BackgroundPoolConfig) *BackgroundPool {
	workers := cfg.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
		if workers < 4 {
			workers = 4
		}
	}
	qSize := cfg.QueueSize
	if qSize <= 0 {
		qSize = 1024
	}
	timeout := cfg.TaskTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &BackgroundPool{
		workers:     workers,
		queueSize:   qSize,
		taskTimeout: timeout,
		overflow:    cfg.Overflow,
		jobs:        make(chan bgTask, qSize),
		stopCh:      make(chan struct{}),
	}
}

func (p *BackgroundPool) ensureStarted() {
	p.initOnce.Do(func() {
		for range p.workers {
			go p.worker()
		}
	})
}

func (p *BackgroundPool) worker() {
	for {
		select {
		case job := <-p.jobs:
			p.runJob(job)
		case <-p.stopCh:
			for {
				select {
				case job := <-p.jobs:
					p.runJob(job)
				default:
					return
				}
			}
		}
	}
}

func (p *BackgroundPool) runJob(job bgTask) {
	defer p.wg.Done()
	defer func() {
		if rec := recover(); rec != nil {
			DefaultMetrics.IncBackground(false, true, false)
			slog.Error("welsip.background panic",
				"task", job.name,
				"panic", rec,
				"stack", string(debug.Stack()),
			)
		}
	}()

	taskCtx, cancel := context.WithTimeout(job.ctx, p.taskTimeout)
	defer cancel()

	if err := job.fn(taskCtx); err != nil {
		DefaultMetrics.IncBackground(false, true, false)
		slog.Error("welsip.background error", "task", job.name, "err", err)
		return
	}
	DefaultMetrics.IncBackground(false, false, false)
}

// Submit enqueues fn to run in the background with a non-canceled copy of ctx (plus TaskTimeout).
// Returns true if accepted (or executed inline under OverflowInline).
func (p *BackgroundPool) Submit(ctx context.Context, name string, fn func(context.Context) error) bool {
	if p == nil || fn == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	p.ensureStarted()

	job := bgTask{
		ctx:  context.WithoutCancel(ctx),
		name: name,
		fn:   fn,
	}

	p.mu.RLock()
	if p.closed {
		p.mu.RUnlock()
		return false
	}
	p.wg.Add(1)
	p.mu.RUnlock()

	switch p.overflow {
	case OverflowBlock:
		select {
		case p.jobs <- job:
			DefaultMetrics.IncBackground(true, false, false)
			return true
		case <-p.stopCh:
			p.wg.Done()
			DefaultMetrics.IncBackground(false, false, true)
			return false
		case <-ctx.Done():
			p.wg.Done()
			DefaultMetrics.IncBackground(false, false, true)
			return false
		}
	case OverflowInline:
		select {
		case p.jobs <- job:
			DefaultMetrics.IncBackground(true, false, false)
			return true
		default:
			DefaultMetrics.IncBackground(true, false, false)
			p.runJob(job)
			return true
		}
	default: // OverflowDrop
		select {
		case p.jobs <- job:
			DefaultMetrics.IncBackground(true, false, false)
			return true
		default:
			p.wg.Done()
			DefaultMetrics.IncBackground(false, false, true)
			slog.Warn("welsip.background queue full; task dropped", "task", name)
			return false
		}
	}
}

// Shutdown prevents new submissions and waits until all queued tasks complete or ctx expires.
func (p *BackgroundPool) Shutdown(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.stopCh)
	}
	p.mu.Unlock()

	done := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(done)
	}()

	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
