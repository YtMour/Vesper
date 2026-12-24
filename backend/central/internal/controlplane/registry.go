// Package controlplane implements the agent control stream (ADR-0001):
// per-agent stream registry + AgentService.Stream handler.
//
// Identity comes from the mTLS peer certificate SAN URI
// (vesper://agent/<agent_id>); Hello.agent_id is an early-reject cross-check.
// Central -> agent messages are queued per stream (Dispatch/Reconcile/
// Cancel/MetricsAck/AuditAck); agent -> central messages are handled inline
// (Hello/Heartbeat/TaskAck/TaskProgress/TaskResult/JournalBatch/MetricsBatch/
// RootdAuditBatch/AuditLossReport).
package controlplane

import (
	"errors"
	"sync"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// ErrNoStream: the agent has no live stream.
var ErrNoStream = errors.New("controlplane: no live stream for agent")

// ErrStreamFull: the agent's send queue is saturated (backpressure: the task
// engine treats it as "agent slow", not a drop).
var ErrStreamFull = errors.New("controlplane: agent send queue full")

// streamHandle is one live agent stream.
//
// Send-channel lifecycle (M2.1.2-A.1 final verification): Send is NEVER
// closed. Senders (Dispatch, the MetricsAck path, any future queue) push
// into the buffered channel; the send loop drains it and exits on the kick
// channel or a wire error. Closing Send was the source of a send-on-closed
// race: Dispatch reads the handle under the registry mutex, releases it,
// then sends — a concurrent Remove (or the §4 replace-close) could close
// Send in between. With no closer, the race class is gone by construction;
// a message queued into a dying handle simply sits in the buffer until the
// handle is garbage-collected (the task engine's journal/reconcile is the
// delivery guarantee, not the channel).
type streamHandle struct {
	AgentID string
	Send    chan *vespercv1.CentralMessage
	// kick terminates the stream. Closed by Kick (M2.1.2 task F5:
	// re-enrollment supersedes the old certificate), by Register when a
	// newer stream replaces this handle (M2.1.2-A.1 task B6), and by Remove
	// so the send loop unwinds. kickOnce guards the multiple callers.
	kick     chan struct{}
	kickOnce sync.Once
}

// Kick marks the handle for termination; the Stream handler observes it and
// returns, closing the wire stream. The agent reconnects and is rejected at
// Hello by the superseded/revoked certificate check.
func (h *streamHandle) Kick() {
	h.kickOnce.Do(func() { close(h.kick) })
}

// Kicked reports whether Kick was called.
func (h *streamHandle) Kicked() bool {
	select {
	case <-h.kick:
		return true
	default:
		return false
	}
}

// Registry maps agent IDs to live streams. A reconnecting agent replaces its
// previous handle (single stream per agent; the old one drains on close).
type Registry struct {
	mu      sync.Mutex
	streams map[string]*streamHandle
}

// NewRegistry builds an empty registry.
func NewRegistry() *Registry {
	return &Registry{streams: make(map[string]*streamHandle)}
}

// Register installs a stream for agentID and returns the new handle plus the
// replaced handle (nil on first connect). The replaced handle is KICKED here
// (under the mutex, once-guarded) so its send loop and Stream handler unwind
// — no channel close is involved, hence no send-on-closed race with
// Dispatch senders that already hold the old handle (M2.1.2-A.1 task B6).
func (r *Registry) Register(agentID string, sendSize int) (*streamHandle, *streamHandle) {
	h := &streamHandle{
		AgentID: agentID,
		Send:    make(chan *vespercv1.CentralMessage, sendSize),
		kick:    make(chan struct{}),
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	old := r.streams[agentID]
	r.streams[agentID] = h
	if old != nil {
		old.Kick()
	}
	return h, old
}

// Kick terminates the live stream for agentID (if any) and reports whether
// one was found. Used by the enrollment supersede path (task F5).
func (r *Registry) Kick(agentID string) bool {
	r.mu.Lock()
	h, ok := r.streams[agentID]
	r.mu.Unlock()
	if !ok {
		return false
	}
	h.Kick()
	return true
}

// Kicked reports whether agentID's current handle was kicked.
func (r *Registry) Kicked(agentID string) bool {
	r.mu.Lock()
	h, ok := r.streams[agentID]
	r.mu.Unlock()
	return ok && h.Kicked()
}

// Remove unregisters h if it is still the current handle for agentID and
// kicks it so the send loop unwinds. The kick is once-guarded and harmless
// when the handle was already kicked (replace, enrollment supersede, or a
// prior error-path Remove).
func (r *Registry) Remove(agentID string, h *streamHandle) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cur, ok := r.streams[agentID]; ok && cur == h {
		delete(r.streams, agentID)
		h.Kick()
	}
}

// Count returns the number of live streams.
func (r *Registry) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.streams)
}

// Has reports whether agentID currently has a live stream.
func (r *Registry) Has(agentID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.streams[agentID]
	return ok
}

// Dispatch pushes one message to the agent's current stream.
func (r *Registry) Dispatch(agentID string, msg *vespercv1.CentralMessage) error {
	r.mu.Lock()
	h, ok := r.streams[agentID]
	r.mu.Unlock()
	if !ok {
		return ErrNoStream
	}
	select {
	case h.Send <- msg:
		return nil
	default:
		return ErrStreamFull
	}
}

// RequestReconcile asks the agent to resend its journal from fromSeq.
func (r *Registry) RequestReconcile(agentID string, fromSeq int64) error {
	return r.Dispatch(agentID, &vespercv1.CentralMessage{
		Payload: &vespercv1.CentralMessage_Reconcile{
			Reconcile: &vespercv1.ReconcileRequest{FromSeq: fromSeq},
		},
	})
}

// CancelTask sends a task cancellation to the agent.
func (r *Registry) CancelTask(agentID, taskID, actor string, ts int64) error {
	return r.Dispatch(agentID, &vespercv1.CentralMessage{
		Payload: &vespercv1.CentralMessage_Cancel{
			Cancel: &vespercv1.CancelTask{TaskId: taskID, Actor: actor, Ts: ts},
		},
	})
}
