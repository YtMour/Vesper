package transport

import (
	"errors"
	"testing"
)

// TestResolveAgentID covers M2.1.2-A.1 task A: the running process re-reads
// its identity from the store on every probe, so a completed re-enrollment
// (new cert + new store meta) recovers without a restart.
func TestResolveAgentID(t *testing.T) {
	// nil fn: static value.
	tr := New(Options{AgentID: "static-id"})
	if got := tr.resolveAgentID(); got != "static-id" {
		t.Fatalf("nil fn: %q", got)
	}
	// fn ok: store value wins.
	tr = New(Options{
		AgentID:   "static-id",
		AgentIDFn: func() (string, error) { return "fresh-id", nil },
	})
	if got := tr.resolveAgentID(); got != "fresh-id" {
		t.Fatalf("fn ok: %q", got)
	}
	// fn error: fall back to static (last known identity).
	tr = New(Options{
		AgentID: "static-id",
		AgentIDFn: func() (string, error) {
			return "", errors.New("store locked")
		},
	})
	if got := tr.resolveAgentID(); got != "static-id" {
		t.Fatalf("fn err: %q", got)
	}
	// fn empty string: fall back to static.
	tr = New(Options{
		AgentID:   "static-id",
		AgentIDFn: func() (string, error) { return "", nil },
	})
	if got := tr.resolveAgentID(); got != "static-id" {
		t.Fatalf("fn empty: %q", got)
	}
}
