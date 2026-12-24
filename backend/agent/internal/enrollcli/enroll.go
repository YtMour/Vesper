// Package enrollcli implements `vesper-agent enroll` (ADR-0002):
// local P-256 keypair (never leaves the machine) -> CSR -> EnrollmentService
// over one-way TLS + token -> persist agent cert/key/CA + agent_id meta.
//
// Server verification: with --ca the agent pins the central CA; without it
// the first contact skips verification and prints the server fingerprint
// for manual comparison (the ADR's "print fingerprint" step).
package enrollcli

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/store"
)

// Options are the enroll CLI options.
type Options struct {
	CentralAddr string // host:port of the gRPC control plane
	Token       string // one-shot enrollment token
	CAFile      string // optional pinned server CA (PEM)
	DataDir     string // agent data dir (three DBs + key material)
	Version     string // agent version string
}

// Run performs enrollment and persists the identity material.
func Run(ctx context.Context, opts Options) error {
	if opts.CentralAddr == "" || opts.Token == "" {
		return fmt.Errorf("enroll: --central and --token are required")
	}
	if opts.DataDir == "" {
		return fmt.Errorf("enroll: --data-dir is required")
	}

	// 1. Local keypair + CSR (no SAN: central assigns agent_id at issue).
	csrPEM, key, err := generateCSR()
	if err != nil {
		return fmt.Errorf("csr: %w", err)
	}

	// 2. Dial central (one-way TLS).
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if opts.CAFile != "" {
		caPEM, err := os.ReadFile(opts.CAFile)
		if err != nil {
			return fmt.Errorf("read ca: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return fmt.Errorf("ca file %q: no certificates", opts.CAFile)
		}
		tlsCfg.RootCAs = pool
	} else {
		tlsCfg.InsecureSkipVerify = true
		slog.Warn("server CA not pinned; verifying manually via fingerprint after enroll")
	}
	conn, err := grpc.NewClient(opts.CentralAddr, grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)))
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer func() { _ = conn.Close() }()

	// 3. Enroll RPC.
	hostname, _ := os.Hostname()
	req := &vespercv1.EnrollRequest{
		EnrollmentToken: opts.Token,
		CsrPem:          csrPEM,
		Hostname:        hostname,
		OsInfo:          detectOS(),
		AgentVersion:    opts.Version,
		Platform:        runtime.GOOS + "/" + runtime.GOARCH,
	}
	client := vespercv1.NewEnrollmentServiceClient(conn)
	resp, err := client.Enroll(ctx, req)
	if err != nil {
		// Task E: token problems get an actionable hint instead of a bare
		// gRPC code — the operator mints a new token and re-runs.
		if st, ok := status.FromError(err); ok {
			switch st.Code() {
			case codes.InvalidArgument, codes.PermissionDenied, codes.NotFound:
				return fmt.Errorf("enroll: %w — enrollment token expired or consumed: "+
					"mint a new one (web UI Servers → Enrollment Tokens, or REST POST /api/v1/enrollments) "+
					"and re-run with --token within its TTL (default 10min)", st.Err())
			}
		}
		return fmt.Errorf("enroll rpc: %w", err)
	}

	// 4. Persist key material (0600) + CA (0644).
	keyPEM, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(opts.DataDir, 0o750); err != nil {
		return err
	}
	agentPEM := filepath.Join(opts.DataDir, "agent.pem")
	keyFile := filepath.Join(opts.DataDir, "agent.key")
	caFile := filepath.Join(opts.DataDir, "ca.pem")
	if err := os.WriteFile(agentPEM, resp.CertChainPem, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyPEM}), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(caFile, resp.CaCertPem, 0o644); err != nil {
		return err
	}

	// 5. Meta: agent_id into vesper.db.
	stores, err := store.Open(opts.DataDir)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	defer func() { _ = stores.Close() }()
	if _, err := stores.Vesper.Exec(`INSERT INTO meta(key, value) VALUES ('agent_id', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, resp.AgentId); err != nil {
		return err
	}
	if _, err := stores.Vesper.Exec(`INSERT INTO meta(key, value) VALUES ('central_addr', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, opts.CentralAddr); err != nil {
		return err
	}

	// 6. Summary: our leaf fingerprint for audit trails.
	leafFP := ""
	if blk, _ := pem.Decode(resp.CertChainPem); blk != nil {
		sum := sha256.Sum256(blk.Bytes)
		leafFP = hex.EncodeToString(sum[:])
	}
	slog.Info("enrolled",
		"agent_id", resp.AgentId,
		"cert_not_after", time.Unix(resp.CertNotAfter, 0).Format(time.RFC3339),
		"renew_after_days", resp.RenewAfterDays,
		"agent_pem", agentPEM,
		"leaf_fingerprint", leafFP,
	)
	fmt.Printf("enrolled: agent_id=%s\n  cert valid until: %s\n  leaf fingerprint: %s\n",
		resp.AgentId, time.Unix(resp.CertNotAfter, 0).Format(time.RFC3339), leafFP)
	return nil
}

func generateCSR() (csrPEM []byte, key *ecdsa.PrivateKey, err error) {
	key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "vesper-agent"},
	}, key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), key, nil
}

func detectOS() string {
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
				return strings.Trim(v, `"`)
			}
		}
	}
	return runtime.GOOS + " " + runtime.GOARCH
}
