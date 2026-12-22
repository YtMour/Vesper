// Package eventbus is the in-process fan-out bus behind the SSE event
// stream: controlplane (agent connected/disconnected) and taskengine (task
// state changes) publish; the SSE endpoint subscribes per connection.
package eventbus

import (
	"sync"
	"sync/atomic"
)

// Event is one bus message.
type Event struct {
	Type     string `json:"type"`  // server.connected | server.disconnected | task.state | audit.appended
	Topic    string `json:"topic"` // servers | tasks | audit
	ServerID string `json:"server_id,omitempty"`
	Payload  any    `json:"payload"`
	Seq      int64  `json:"seq"`
}

// Bus fans events out to subscribers (buffered per subscriber; slow
// subscribers drop rather than block publishers).
type Bus struct {
	mu   sync.RWMutex
	subs map[chan Event]struct{}
	seq  atomic.Int64
}

// New builds an empty bus.
func New() *Bus {
	return &Bus{subs: map[chan Event]struct{}{}}
}

// Publish fans one event out (non-blocking per subscriber).
func (b *Bus) Publish(e Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	e.Seq = b.seq.Add(1)
	for ch := range b.subs {
		select {
		case ch <- e:
		default: // slow consumer: drop (SSE clients replay via REST)
		}
	}
}

// Subscribe returns an event channel + an unsubscribe func.
func (b *Bus) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}

// Subscribers returns the current subscriber count (tests/metrics).
func (b *Bus) Subscribers() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.subs)
}
