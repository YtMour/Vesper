package grpcsrv

import (
	"net"
	"sync"
	"testing"
	"time"
)

// pipeListener hands out pre-built conns from a queue.
type pipeListener struct {
	mu    sync.Mutex
	conns []net.Conn
	done  bool
}

func (l *pipeListener) push(c net.Conn) {
	l.mu.Lock()
	l.conns = append(l.conns, c)
	l.mu.Unlock()
}

func (l *pipeListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.conns) == 0 {
		l.done = true
		return nil, net.ErrClosed
	}
	c := l.conns[0]
	l.conns = l.conns[1:]
	return c, nil
}
func (l *pipeListener) Close() error   { return nil }
func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

// TestRateLimitedListener covers task C: the token bucket passes the burst,
// then hands back an already-closed conn (the gRPC accept loop sees an
// instant EOF) and counts the drop.
func TestRateLimitedListener(t *testing.T) {
	inner := &pipeListener{}
	l := NewRateLimitedListener(inner, 0.001, 2) // 1 token / 1000s, burst 2

	// Two accepts inside the burst.
	for i := 0; i < 2; i++ {
		srv, cli := net.Pipe()
		inner.push(srv)
		got, err := l.Accept()
		if err != nil {
			t.Fatalf("accept %d: %v", i, err)
		}
		if _, ok := got.(closedConn); ok {
			t.Fatalf("accept %d was rate-limited inside burst", i)
		}
		got.Close()
		cli.Close()
	}

	// Third: bucket empty -> closed conn + drop counted.
	srv, cli := net.Pipe()
	inner.push(srv)
	got, err := l.Accept()
	if err != nil {
		t.Fatalf("accept 3: %v", err)
	}
	cc, ok := got.(closedConn)
	if !ok {
		t.Fatal("third accept not rate-limited")
	}
	if _, err := cc.Read(make([]byte, 1)); err == nil {
		t.Fatal("closed conn readable")
	}
	if got.RemoteAddr() == nil {
		t.Fatal("closed conn lost remote addr")
	}
	cli.Close()
	if l.Dropped() != 1 {
		t.Fatalf("dropped = %d, want 1", l.Dropped())
	}

	// Refill: advance the clock past one token period.
	l.mu.Lock()
	l.last = l.last.Add(-time.Hour)
	l.mu.Unlock()
	srv2, cli2 := net.Pipe()
	inner.push(srv2)
	got2, err := l.Accept()
	if err != nil {
		t.Fatalf("accept after refill: %v", err)
	}
	if _, ok := got2.(closedConn); ok {
		t.Fatal("still rate-limited after refill")
	}
	got2.Close()
	cli2.Close()
}

// --- M2.1.2-A.1 task D: fleet-reconnect simulations -------------------------

// simEnv is a listener + queue of piped conns with an injectable clock.
type simEnv struct {
	l     *RateLimitedListener
	inner *pipeListener
	clock time.Time
}

func newSimEnv(rate, burst float64) *simEnv {
	inner := &pipeListener{}
	l := NewRateLimitedListener(inner, rate, burst)
	e := &simEnv{l: l, inner: inner, clock: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	l.nowFn = func() time.Time { return e.clock }
	l.last = e.clock
	return e
}

// push adds n fresh piped conns.
func (e *simEnv) push(n int) []net.Conn {
	out := make([]net.Conn, 0, n)
	for i := 0; i < n; i++ {
		srv, _ := net.Pipe()
		e.inner.push(srv)
		out = append(out, srv)
	}
	return out
}

// acceptN drains up to n queued accepts, returning how many passed the
// bucket (rate-limited conns count as attempts, not passes).
func (e *simEnv) acceptN(n int) (passed int) {
	for i := 0; i < n; i++ {
		c, err := e.l.Accept()
		if err != nil {
			return passed
		}
		if _, closed := c.(closedConn); closed {
			continue // dropped, keep draining
		}
		passed++
		c.Close()
	}
	return passed
}

// TestSimSingleAgentFlood: one agent hammering accepts — burst passes, the
// rest are rate-limited and counted; after the bucket refills, accepts flow
// again (storm ends -> recovery, no permanent wedge).
func TestSimSingleAgentFlood(t *testing.T) {
	e := newSimEnv(10, 32)
	e.push(100)
	if got := e.acceptN(100); got != 32 {
		t.Fatalf("flood passed %d, want burst 32", got)
	}
	if e.l.Dropped() != 68 {
		t.Fatalf("dropped = %d, want 68", e.l.Dropped())
	}
	// Bucket empty: 4 more conns queued -> all limited.
	e.push(4)
	if got := e.acceptN(4); got != 0 {
		t.Fatalf("post-flood passed %d, want 0", got)
	}
	// 5 seconds of refill = 50 tokens (capped at burst 32).
	e.clock = e.clock.Add(5 * time.Second)
	e.push(4) // fresh conns: the previous 4 were popped and closed
	if got := e.acceptN(4); got != 4 {
		t.Fatalf("after refill passed %d, want 4", got)
	}
}

// TestSimFiveAgentsConcurrent: five agents reconnecting at once all fit the
// burst — zero drops.
func TestSimFiveAgentsConcurrent(t *testing.T) {
	e := newSimEnv(10, 32)
	e.push(5)
	if got := e.acceptN(5); got != 5 {
		t.Fatalf("5-agent burst passed %d, want 5", got)
	}
	if e.l.Dropped() != 0 {
		t.Fatalf("dropped = %d, want 0", e.l.Dropped())
	}
}

// TestSimTwentyAgentsReconnect: the fleet-reconnect worst case — 20 agents
// reconnecting simultaneously (central restart scenario) all fit burst 32.
func TestSimTwentyAgentsReconnect(t *testing.T) {
	e := newSimEnv(10, 32)
	e.push(20)
	if got := e.acceptN(20); got != 20 {
		t.Fatalf("20-agent reconnect passed %d, want 20", got)
	}
	if e.l.Dropped() != 0 {
		t.Fatalf("dropped = %d, want 0", e.l.Dropped())
	}
}

// TestSimStormRecovery: a 200-conn storm (68+ dropped) followed by quiet —
// accepts recover continuously at the refill rate, never permanently wedged.
func TestSimStormRecovery(t *testing.T) {
	e := newSimEnv(10, 32)
	e.push(200)
	e.acceptN(200) // burst 32 pass, rest dropped (closed conns)
	droppedAfterStorm := e.l.Dropped()
	if droppedAfterStorm != 168 {
		t.Fatalf("storm drops = %d, want 168", droppedAfterStorm)
	}
	// Recovery window: +3s = 30 tokens.
	e.clock = e.clock.Add(3 * time.Second)
	e.push(30)
	if got := e.acceptN(30); got != 30 {
		t.Fatalf("recovery passed %d, want 30", got)
	}
	// And a second window: +1s = 10 tokens.
	e.clock = e.clock.Add(time.Second)
	e.push(10)
	if got := e.acceptN(10); got != 10 {
		t.Fatalf("second window passed %d, want 10", got)
	}
}

// TestSimNormalPlusAbnormal: an abnormal agent floods while a normal agent
// connects — the normal agent is delayed by at most the bucket drain, never
// blocked forever (global bucket property, documented for the fleet case).
func TestSimNormalPlusAbnormal(t *testing.T) {
	e := newSimEnv(10, 32)
	// Abnormal agent floods first (drains the bucket).
	e.push(32)
	e.acceptN(32)
	// Normal agent arrives immediately: limited now...
	e.push(1)
	if got := e.acceptN(1); got != 0 {
		t.Fatalf("normal agent during storm passed %d, want 0", got)
	}
	// ...and passes once one token refills (1s at rate 10/s).
	e.clock = e.clock.Add(time.Second)
	e.push(1)
	if got := e.acceptN(1); got != 1 {
		t.Fatalf("normal agent after refill passed %d, want 1", got)
	}
}
