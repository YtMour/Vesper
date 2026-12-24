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
