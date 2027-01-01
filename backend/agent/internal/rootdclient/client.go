// Package rootdclient is the agent-side client for the root Helper's UDS
// channel (ADR-0011): Invoke privileged ops over gRPC-on-UDS. Identity at the
// other end is SO_PEERCRED (kernel), so the transport is plain — no mTLS on
// the helper lane, the socket file mode + peer check are the boundary.
package rootdclient

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

// Client dials the helper socket lazily and keeps one connection.
type Client struct {
	sockPath    string
	dialTimeout time.Duration

	client vespercv1.PrivilegedServiceClient
	conn   *grpc.ClientConn

	// Health probe cache: heartbeat asks every few seconds, the canary
	// probe runs at most once per probeTTL.
	probeTTL  time.Duration
	hm        sync.Mutex
	lastProbe time.Time
	healthy   bool
	hVersion  string
}

// New builds a client (no dial until first Invoke).
func New(sockPath string) *Client {
	return &Client{sockPath: sockPath, dialTimeout: 5 * time.Second, probeTTL: 10 * time.Second}
}

// Healthy probes the helper with canary.whoami (cached for probeTTL) and
// reports (healthy, helper version).
func (c *Client) Healthy(ctx context.Context) (bool, string) {
	c.hm.Lock()
	if time.Since(c.lastProbe) < c.probeTTL {
		defer c.hm.Unlock()
		return c.healthy, c.hVersion
	}
	c.hm.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	var resp vespercv1.CanaryWhoamiResponse
	pr, err := c.Invoke(probeCtx, "canary.whoami", &vespercv1.CanaryWhoamiRequest{}, &resp, "canary-probe", "canary-probe")

	c.hm.Lock()
	defer c.hm.Unlock()
	c.lastProbe = time.Now()
	c.healthy = err == nil && pr.GetOk()
	if c.healthy {
		c.hVersion = resp.GetHelperVersion()
	}
	return c.healthy, c.hVersion
}

func (c *Client) ensureConn(ctx context.Context) (vespercv1.PrivilegedServiceClient, error) {
	if c.client != nil {
		return c.client, nil
	}
	// Cross-platform UDS target: a bare "unix://"+path target breaks on
	// windows (drive-letter colons parse as host:port), so dial the socket
	// explicitly through a context dialer under a passthrough target.
	dialer := func(ctx context.Context, _ string) (net.Conn, error) {
		d := net.Dialer{Timeout: c.dialTimeout}
		return d.DialContext(ctx, "unix", c.sockPath)
	}
	conn, err := grpc.NewClient("passthrough:///vesper-rootd",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(dialer))
	if err != nil {
		return nil, fmt.Errorf("rootdclient: dial %s: %w", c.sockPath, err)
	}
	c.conn = conn
	c.client = vespercv1.NewPrivilegedServiceClient(conn)
	return c.client, nil
}

// Invoke runs one privileged op. params/result are per-op proto messages;
// sessionId propagates the task/correlation id into the rootd audit records
// (PrivilegedRequest.SessionId is audited on both intent and result), so the
// task ↔ audit chain joins on one key.
func (c *Client) Invoke(ctx context.Context, op string, params, result proto.Message, idempotencyKey, sessionId string) (*vespercv1.PrivilegedResponse, error) {
	cli, err := c.ensureConn(ctx)
	if err != nil {
		return nil, err
	}
	req := &vespercv1.PrivilegedRequest{Op: op, IdempotencyKey: idempotencyKey, SessionId: sessionId}
	if params != nil {
		// PrivilegedRequest.Params carries raw per-op message bytes (the
		// registry resolves the type); no Any wrapper on the helper lane.
		b, err := proto.Marshal(params)
		if err != nil {
			return nil, err
		}
		req.Params = b
	}
	resp, err := cli.Invoke(ctx, req)
	if err != nil {
		// Drop the stale conn so the next call redials.
		c.reset()
		return nil, fmt.Errorf("rootdclient: invoke %s: %w", op, err)
	}
	if result != nil && len(resp.GetResult()) > 0 {
		if err := proto.Unmarshal(resp.GetResult(), result); err != nil {
			return resp, fmt.Errorf("rootdclient: decode result: %w", err)
		}
	}
	return resp, nil
}

// InvokeStream opens the concurrent lane stream (terminal pty, M2.11). The
// caller owns the stream: Send PrivilegedRequests (lane frames keyed by
// SessionId), Recv PrivilegedFrames. Stream death is the caller's to detect —
// the conn stays for Invoke; a dead lane stream is reopened by the caller.
func (c *Client) InvokeStream(ctx context.Context) (vespercv1.PrivilegedService_InvokeStreamClient, error) {
	cli, err := c.ensureConn(ctx)
	if err != nil {
		return nil, err
	}
	st, err := cli.InvokeStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("rootdclient: invoke stream: %w", err)
	}
	return st, nil
}

func (c *Client) reset() {
	if c.conn != nil {
		_ = c.conn.Close() // connection is already failing; next Invoke dials fresh
	}
	c.conn = nil
	c.client = nil
}

// Close releases the connection.
func (c *Client) Close() { c.reset() }
