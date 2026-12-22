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
	"net"
	"os"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/enrollment"
	"github.com/vesper/vesper/backend/central/internal/pki"
)

// New builds the gRPC server with enrollment + control plane registered.
func New(pkiDir string, ca *pki.CA, enroll *enrollment.Service, agent vespercv1.AgentServiceServer) (*grpc.Server, error) {
	hostname, _ := os.Hostname()
	leaf, err := pki.EnsureServerLeaf(pkiDir, ca,
		[]string{"localhost", hostname},
		[]net.IP{{127, 0, 0, 1}, {0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}})
	if err != nil {
		return nil, fmt.Errorf("server leaf: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca.CertPEM) {
		return nil, fmt.Errorf("server leaf: ca pool empty")
	}
	creds := credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{leaf},
		ClientCAs:    pool,
		// Requested, not required: enrollment contacts have no client cert yet.
		ClientAuth: tls.RequestClientCert,
		MinVersion: tls.VersionTLS12,
	})
	s := grpc.NewServer(
		grpc.Creds(creds),
		grpc.MaxRecvMsgSize(4<<20), // 4MB (CSR + future batches)
		grpc.MaxSendMsgSize(8<<20), // 8MB (cert chains + audit batches)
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
