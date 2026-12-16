package welsiprt

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"
)

// EventBus is a topic-based pub/sub interface for <subscribe> handlers.
type EventBus interface {
	Publish(ctx context.Context, topic string, payload any) error
	Subscribe(topic string, fn func(ctx context.Context, payload []byte) error)
}

// MemoryEventBus is an in-process JSON EventBus suitable for single-node deployments and tests.
type MemoryEventBus struct {
	mu   sync.RWMutex
	subs map[string][]func(ctx context.Context, payload []byte) error
}

// NewMemoryEventBus constructs a MemoryEventBus.
func NewMemoryEventBus() *MemoryEventBus {
	return &MemoryEventBus{
		subs: make(map[string][]func(ctx context.Context, payload []byte) error),
	}
}

func (b *MemoryEventBus) Subscribe(topic string, fn func(ctx context.Context, payload []byte) error) {
	b.mu.Lock()
	b.subs[topic] = append(b.subs[topic], fn)
	b.mu.Unlock()
}

func (b *MemoryEventBus) Publish(ctx context.Context, topic string, payload any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	b.mu.RLock()
	handlers := append([]func(context.Context, []byte) error(nil), b.subs[topic]...)
	b.mu.RUnlock()

	for _, h := range handlers {
		if err := h(ctx, raw); err != nil {
			return err
		}
	}
	return nil
}

// Worker represents a background worker managed by the application lifecycle.
type Worker interface {
	Start(ctx context.Context)
}

// CronWorker periodically invokes fn on a fixed interval until ctx is cancelled.
type CronWorker struct {
	name     string
	interval time.Duration
	fn       func(context.Context) error
}

// NewCronWorker constructs a CronWorker.
func NewCronWorker(name string, interval time.Duration, fn func(context.Context) error) *CronWorker {
	if interval <= 0 {
		interval = time.Minute
	}
	return &CronWorker{name: name, interval: interval, fn: fn}
}

func (w *CronWorker) Start(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := w.fn(ctx)
			DefaultMetrics.IncCron(w.name, err != nil)
			if err != nil {
				slog.Error("welsip.cron error", "worker", w.name, "err", err)
			}
		}
	}
}
