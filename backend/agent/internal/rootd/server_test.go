package rootd

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/grpc"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/rootdclient"
)

// startRootd boots rootd on a short UDS path and returns the client + writer.
func startRootd(t *testing.T, allowedUIDs []string) (*rootdclient.Client, *AuditWriter) {
	t.Helper()
	dir, err := os.MkdirTemp("", "rd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "r.sock")

	audit, err := NewAuditWriter(filepath.Join(dir, "audit"), 0, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(audit.Close)

	reg := NewRootRegistry()
	if err := RegisterCanary(reg); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(reg, audit, allowedUIDs)

	lis, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("unix listen (path too long?): %v", err)
	}
	grpcSrv := grpc.NewServer()
	vespercv1.RegisterPrivilegedServiceServer(grpcSrv, srv)
	go grpcSrv.Serve(lis)
	t.Cleanup(grpcSrv.GracefulStop)

	cli := rootdclient.New(sock)
	t.Cleanup(cli.Close)
	return cli, audit
}

func TestCanaryInvoke(t *testing.T) {
	cli, audit := startRootd(t, nil)
	var resp vespercv1.CanaryWhoamiResponse
	pr, err := cli.Invoke(context.Background(), "canary.whoami",
		&vespercv1.CanaryWhoamiRequest{}, &resp, "idem-1", "idem-1")
	if err != nil {
		t.Fatal(err)
	}
	if !pr.Ok {
		t.Fatalf("not ok: %s (%s)", pr.Error, pr.ErrorCode)
	}
	if resp.Hostname == "" || len(resp.Ops) == 0 || resp.Ops[0] != "canary.whoami" {
		t.Errorf("canary: hostname=%q ops=%v", resp.Hostname, resp.Ops)
	}
	if pr.DurationMs < 0 {
		t.Errorf("duration: %d", pr.DurationMs)
	}
	// Audit trail carries the result record.
	gen, seq := audit.Cursor()
	if gen != 1 || seq != 1 {
		t.Errorf("audit cursor: %d:%d", gen, seq)
	}
}

func TestUnknownOp(t *testing.T) {
	cli, _ := startRootd(t, nil)
	pr, err := cli.Invoke(context.Background(), "ghost.op",
		&vespercv1.CanaryWhoamiRequest{}, &vespercv1.CanaryWhoamiResponse{}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Ok || pr.ErrorCode != "op_not_found" {
		t.Errorf("unknown op: ok=%v code=%s", pr.Ok, pr.ErrorCode)
	}
}

func TestWhitelistDenied(t *testing.T) {
	// Whitelist only root:0:0; the dev-box peer is the current user.
	cli, _ := startRootd(t, []string{"0:0"})
	_, err := cli.Invoke(context.Background(), "canary.whoami",
		&vespercv1.CanaryWhoamiRequest{}, &vespercv1.CanaryWhoamiResponse{}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	// The error surfaces via the response (ok=false), not the RPC.
	pr, err := cli.Invoke(context.Background(), "canary.whoami",
		&vespercv1.CanaryWhoamiRequest{}, &vespercv1.CanaryWhoamiResponse{}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Ok || pr.ErrorCode != "peer_denied" {
		t.Errorf("whitelist: ok=%v code=%s err=%s", pr.Ok, pr.ErrorCode, pr.Error)
	}
}
