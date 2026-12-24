// Package grpcsrv builds the central gRPC server: TLS credentials from the
// PKI dir (server leaf signed by the agent CA), enrollment service now,
// AgentService (mTLS control plane) with its own commit.
//
// Client certificates are REQUESTED at the transport level (RequestAnyClientCert)
// because enrollment is first contact without one; AgentService.Stream
// enforces a verified peer certificate per-RPC (ADR-0002).
package grpcsrv

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/enrollment"
	"github.com/vesper/vesper/backend/central/internal/pki"
)

// New builds the gRPC server with enrollment + control plane registered.
// publicSANs are extra IP/DNS SANs (config VESPER_GRPC_PUBLIC_SAN) added to
// the server leaf so remote agents can verify central on a public address
// (M2.1.2 task B). The set is operator configuration — never taken from a
// client. SAN reconciliation lives in pki.EnsureServerLeaf: a reissue only
// happens when the on-disk leaf does not cover the requested set.
func New(pkiDir string, ca *pki.CA, enroll *enrollment.Service, agent vespercv1.AgentServiceServer, publicSANs []string) (*grpc.Server, error) {
	hostname, _ := os.Hostname()
	dnsNames := []string{"localhost", hostname}
	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	for _, san := range publicSANs {
		if ip := net.ParseIP(san); ip != nil {
			ips = append(ips, ip)
			continue
		}
		dnsNames = append(dnsNames, san)
	}
	leaf, err := pki.EnsureServerLeaf(pkiDir, ca, dnsNames, ips)
	if err != nil {
		return nil, fmt.Errorf("server leaf: %w", err)
	}
	logLeafExpiry(leaf)
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca.CertPEM) {
		return nil, fmt.Errorf("server leaf: ca pool empty")
	}
	creds := credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{leaf},
		ClientCAs:    pool,
		// Requested, not required: enrollment contacts have no client cert yet.
		// A successful unauthenticated TLS handshake is NOT identity — the
		// Stream handler re-verifies the peer chain against the agent CA and
		// binds the identity to the SAN URI (task C).
		ClientAuth: tls.RequestClientCert,
		MinVersion: tls.VersionTLS12,
	})
	s := grpc.NewServer(
		grpc.Creds(creds),
		grpc.MaxRecvMsgSize(4<<20), // 4MB (CSR + future batches)
		grpc.MaxSendMsgSize(8<<20), // 8MB (cert chains + audit batches)
		// Keepalive enforcement: agents ping every 30s; client pings stricter
		// than 10s are violations (cheap flood guard on the public listener).
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             10 * time.Second,
			PermitWithoutStream: true,
		}),
	)
	vespercv1.RegisterEnrollmentServiceServer(s, &enrollmentAdapter{svc: enroll})
	vespercv1.RegisterAgentServiceServer(s, agent)
	return s, nil
}

// enrollmentAdapter maps the gRPC enrollment service onto the domain service.
type enrollmentAdapter struct {
	vespercv1.UnimplementedEnrollmentServiceServer
	svc *enrollment.Service
}

// Enroll implements vesper.v1.EnrollmentService.
func (a *enrollmentAdapter) Enroll(ctx context.Context, req *vespercv1.EnrollRequest) (*vespercv1.EnrollResponse, error) {
	res, err := a.svc.Enroll(ctx, req.EnrollmentToken, req)
	if err != nil {
		return nil, err
	}
	return &vespercv1.EnrollResponse{
		AgentId:        res.AgentID,
		CertChainPem:   res.CertPEM,
		CaCertPem:      res.CAPem,
		CertNotAfter:   res.NotAfter.Unix(),
		RenewAfterDays: res.RenewAfterDays,
		CertStatus:     "issued",
	}, nil
}

// logLeafExpiry records the server leaf lifetime and warns inside the 60-day
// renewal window (M2.1.2 task F / L1 observability).
func logLeafExpiry(leaf tls.Certificate) {
	if len(leaf.Certificate) == 0 {
		return
	}
	cert, err := x509.ParseCertificate(leaf.Certificate[0])
	if err != nil {
		return
	}
	days := int(time.Until(cert.NotAfter).Hours() / 24)
	if days < 60 {
		slog.Warn("server leaf expires soon", "not_after", cert.NotAfter, "days_remaining", days)
		return
	}
	slog.Info("server leaf loaded", "not_after", cert.NotAfter, "days_remaining", days)
}
