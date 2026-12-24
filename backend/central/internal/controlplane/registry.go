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
type streamHandle struct {
	AgentID string
	Send    chan *vespercv1.CentralMessage
	// kick is closed by Kick (M2.1.2 task F5: re-enrollment supersedes the
	// old certificate and actively terminates the old stream instead of
	// waiting for it to drop). kickOnce guards the double close.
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
// replaced handle (nil on first connect). The caller closes the replaced
// handle's channel when its send loop exits.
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

// Remove unregisters h if it is still the current handle for agentID.
func (r *Registry) Remove(agentID string, h *streamHandle) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cur, ok := r.streams[agentID]; ok && cur == h {
		delete(r.streams, agentID)
		close(h.Send)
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
