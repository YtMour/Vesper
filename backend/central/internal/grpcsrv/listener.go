package grpcsrv

import (
	"log/slog"
	"net"
	"sync"
	"time"
)

// RateLimitedListener wraps net.Listener with a token bucket on Accept
// (M2.1.2 task C: unauthenticated-connection resource bound on the public
// 8443 listener). An unauthenticated TLS handshake is cheap but not free —
// the bucket caps connection acceptance so a flood of unauthenticated
// handshakes cannot exhaust central's goroutine/fd budget. Rejected accepts
// return an already-closed connection (the gRPC accept loop sees an instant
// EOF and continues), so the listener never wedges.
type RateLimitedListener struct {
	net.Listener
	mu       sync.Mutex
	tokens   float64
	rate     float64 // tokens per second
	burst    float64 // max tokens
	last     time.Time
	dropped  uint64
	nowFn    func() time.Time
	warnMin  time.Duration // minimum interval between drop warnings
	lastWarn time.Time
}

// NewRateLimitedListener wraps inner with a token bucket (rate per second,
// burst capacity). nowFn is injectable for tests (nil = time.Now).
func NewRateLimitedListener(inner net.Listener, rate, burst float64) *RateLimitedListener {
	return &RateLimitedListener{
		Listener: inner,
		tokens:   burst,
		rate:     rate,
		burst:    burst,
		last:     time.Now(),
		nowFn:    nil,
		warnMin:  10 * time.Second,
	}
}

func (l *RateLimitedListener) now() time.Time {
	if l.nowFn != nil {
		return l.nowFn()
	}
	return time.Now()
}

// tryAccept refills the bucket and consumes one token.
func (l *RateLimitedListener) tryAccept() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := l.now()
	l.tokens += n.Sub(l.last).Seconds() * l.rate
	if l.tokens > l.burst {
		l.tokens = l.burst
	}
	l.last = n
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

// Dropped reports how many accepts were rate-limited.
func (l *RateLimitedListener) Dropped() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dropped
}

// Accept accepts a connection, closing it (with a security log, warned at
// most every warnMin) when the bucket is empty.
func (l *RateLimitedListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if l.tryAccept() {
		return conn, nil
	}
	l.mu.Lock()
	l.dropped++
	warn := l.now().Sub(l.lastWarn) >= l.warnMin
	if warn {
		l.lastWarn = l.now()
	}
	dropped := l.dropped
	l.mu.Unlock()
	if warn {
		slog.Warn("grpc accept rate-limited", "remote", conn.RemoteAddr(), "total_dropped", dropped)
	}
	_ = conn.Close()
	return closedConn{addr: conn.RemoteAddr()}, nil
}

// closedConn is a net.Conn that is already closed — the gRPC transport reads
// an instant EOF and the accept loop moves on.
type closedConn struct{ addr net.Addr }

func (c closedConn) Read([]byte) (int, error)         { return 0, net.ErrClosed }
func (c closedConn) Write(b []byte) (int, error)      { return len(b), nil }
func (c closedConn) Close() error                     { return nil }
func (c closedConn) LocalAddr() net.Addr              { return c.addr }
func (c closedConn) RemoteAddr() net.Addr             { return c.addr }
func (c closedConn) SetDeadline(time.Time) error      { return nil }
func (c closedConn) SetReadDeadline(time.Time) error  { return nil }
func (c closedConn) SetWriteDeadline(time.Time) error { return nil }
