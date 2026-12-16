package welsiprt

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// EventHandler processes an event payload for a subscribed topic.
type EventHandler func(ctx context.Context, payload []byte) error

// EventBus is a topic-based pub/sub interface for <subscribe> handlers.
type EventBus interface {
	Publish(ctx context.Context, topic string, payload any) error
	Subscribe(topic string, fn func(ctx context.Context, payload []byte) error)
}

// MemoryEventBus is an in-process JSON EventBus using lock-free Copy-on-Write snapshots
// so Publish never acquires locks on the hot path.
type MemoryEventBus struct {
	writeMu sync.Mutex
	subs    atomic.Pointer[map[string][]EventHandler]
}

// NewMemoryEventBus constructs a MemoryEventBus.
func NewMemoryEventBus() *MemoryEventBus {
	b := &MemoryEventBus{}
	empty := make(map[string][]EventHandler)
	b.subs.Store(&empty)
	return b
}

func (b *MemoryEventBus) Subscribe(topic string, fn func(ctx context.Context, payload []byte) error) {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()

	cur := b.subs.Load()
	var next map[string][]EventHandler
	if cur != nil {
		next = make(map[string][]EventHandler, len(*cur)+1)
		for k, hs := range *cur {
			next[k] = hs
		}
	} else {
		next = make(map[string][]EventHandler, 1)
	}
	existing := next[topic]
	copied := make([]EventHandler, len(existing)+1)
	copy(copied, existing)
	copied[len(existing)] = fn
	next[topic] = copied
	b.subs.Store(&next)
}

func (b *MemoryEventBus) Publish(ctx context.Context, topic string, payload any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	mPtr := b.subs.Load()
	if mPtr == nil {
		return nil
	}
	handlers := (*mPtr)[topic]
	if len(handlers) == 0 {
		return nil
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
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
