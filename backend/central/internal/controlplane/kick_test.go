package controlplane

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"gorm.io/gorm"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/pki"
)

// TestRegistryKick covers the task F5 registry kick primitive.
func TestRegistryKick(t *testing.T) {
	reg := NewRegistry()
	h, _ := reg.Register("agent-1", 4)
	if reg.Kicked("agent-1") {
		t.Fatal("kicked before Kick")
	}
	if !reg.Kick("agent-1") {
		t.Fatal("Kick reported no stream")
	}
	if !h.Kicked() {
		t.Fatal("handle not kicked")
	}
	// Double kick is safe (sync.Once).
	if !reg.Kick("agent-1") {
		t.Fatal("second Kick lost the stream")
	}
	if reg.Kick("ghost") {
		t.Fatal("Kick on unknown agent reported success")
	}
}

// TestVerifyPeerChain covers task C: the Stream handler re-verifies the mTLS
// peer certificate against the agent CA, so a wrong-CA client cert (which
// RequestClientCert may hand over unverified) never reaches identity.
func TestVerifyPeerChain(t *testing.T) {
	ca, err := pki.GenerateCA()
	if err != nil {
		t.Fatalf("ca: %v", err)
	}
	rogueCA, err := pki.GenerateCA()
	if err != nil {
		t.Fatalf("rogue ca: %v", err)
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	bundle, err := ca.IssueAgent("agent-1", &key.PublicKey, time.Hour)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	rogueKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rogueBundle, err := rogueCA.IssueAgent("agent-1", &rogueKey.PublicKey, time.Hour)
	if err != nil {
		t.Fatalf("rogue issue: %v", err)
	}

	s := &Service{caCert: ca.Cert}
	good := parseCert(t, bundle.CertPEM)
	rogue := parseCert(t, rogueBundle.CertPEM)

	if err := s.verifyPeerChain(tlsCtx(good)); err != nil {
		t.Fatalf("valid chain rejected: %v", err)
	}
	if err := s.verifyPeerChain(tlsCtx(rogue)); err == nil {
		t.Fatal("wrong-CA chain accepted")
	}
	if err := s.verifyPeerChain(context.Background()); err == nil {
		t.Fatal("no peer info accepted")
	}
	if err := s.verifyPeerChain(tlsCtx()); err == nil {
		t.Fatal("no peer certificate accepted")
	}
}

func tlsCtx(certs ...*x509.Certificate) context.Context {
	pr := &peer.Peer{
		Addr:     &net.TCPAddr{},
		AuthInfo: credentials.TLSInfo{State: tls.ConnectionState{PeerCertificates: certs}},
	}
	return peer.NewContext(context.Background(), pr)
}

func parseCert(t *testing.T, chainPEM []byte) *x509.Certificate {
	t.Helper()
	blk, _ := pem.Decode(chainPEM)
	if blk == nil {
		t.Fatal("no pem block")
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return cert
}

// mockStreamServer is a minimal AgentService_StreamServer for Hello-path
// tests: one queued Hello in, captured messages out.
type mockStreamServer struct {
	vespercv1.AgentService_StreamServer // nil embed; only Context/Send/Recv used
	recv                                chan *vespercv1.AgentMessage
	sent                                chan *vespercv1.CentralMessage
	ctx                                 context.Context
	recvAgentID                         string // agent_id carried by the queued Hello
}

func newMockStreamServer() *mockStreamServer {
	return &mockStreamServer{
		recv: make(chan *vespercv1.AgentMessage, 1),
		sent: make(chan *vespercv1.CentralMessage, 4),
		ctx:  context.Background(),
	}
}

func (m *mockStreamServer) Context() context.Context { return m.ctx }
func (m *mockStreamServer) Send(msg *vespercv1.CentralMessage) error {
	m.sent <- msg
	return nil
}
func (m *mockStreamServer) Recv() (*vespercv1.AgentMessage, error) {
	msg, ok := <-m.recv
	if !ok {
		return nil, io.EOF
	}
	return msg, nil
}

func helloMsg(agentID string) *vespercv1.AgentMessage {
	return &vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Hello{
		Hello: &vespercv1.Hello{AgentId: agentID, AgentVersion: "test"},
	}}
}

func newStreamDB(t *testing.T) *gorm.DB {
	t.Helper()
	d, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := d.AutoMigrate(&db.Server{}, &db.Agent{}, &db.AgentCertificate{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return d
}

func seedAgent(t *testing.T, d *gorm.DB, agentID, certID, certStatus string) {
	t.Helper()
	srvID := "srv-1"
	if err := d.Create(&db.Server{ID: srvID, Name: "srv-1"}).Error; err != nil {
		t.Fatalf("server: %v", err)
	}
	if err := d.Create(&db.AgentCertificate{
		ID: certID, AgentID: agentID, SANURI: pki.SANURIPrefix + agentID,
		Status: certStatus, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
	}).Error; err != nil {
		t.Fatalf("cert: %v", err)
	}
	if err := d.Create(&db.Agent{
		ID: agentID, ServerID: srvID, CurrentCertID: &certID, Status: "connected",
	}).Error; err != nil {
		t.Fatalf("agent: %v", err)
	}
}

func runStream(t *testing.T, s *Service, m *mockStreamServer) *vespercv1.CentralMessage {
	t.Helper()
	errCh := make(chan error, 1)
	go func() { errCh <- s.Stream(m) }()
	m.recv <- helloMsg(m.recvAgentID)
	select {
	case msg := <-m.sent:
		return msg
	case err := <-errCh:
		t.Fatalf("stream returned before ack: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("stream timed out")
	}
	return nil
}

// TestStreamHelloCertGates covers the task C/D/F5 Hello gates: superseded
// current cert rejects with cert_superseded, revoked with cert_revoked,
// issued passes, and a Hello/agent_id mismatch rejects.
func TestStreamHelloCertGates(t *testing.T) {
	// superseded -> cert_superseded
	d := newStreamDB(t)
	seedAgent(t, d, "agent-1", "cert-1", "superseded")
	s := New(d, NewRegistry())
	s.PeerAgentID = func(ctx context.Context) (string, error) { return "agent-1", nil }
	m := newMockStreamServer()
	m.recvAgentID = "agent-1"
	ack := runStream(t, s, m).GetHelloAck()
	if ack == nil || ack.Accepted {
		t.Fatalf("superseded not rejected: %+v", ack)
	}
	if ack.RejectReason != "cert_superseded" {
		t.Fatalf("reason = %q, want cert_superseded", ack.RejectReason)
	}

	// revoked -> cert_revoked
	d2 := newStreamDB(t)
	seedAgent(t, d2, "agent-2", "cert-2", "revoked")
	s2 := New(d2, NewRegistry())
	s2.PeerAgentID = func(ctx context.Context) (string, error) { return "agent-2", nil }
	m2 := newMockStreamServer()
	m2.recvAgentID = "agent-2"
	ack2 := runStream(t, s2, m2).GetHelloAck()
	if ack2 == nil || ack2.Accepted || ack2.RejectReason != "cert_revoked" {
		t.Fatalf("revoked gate: %+v", ack2)
	}

	// issued + mismatched Hello -> agent_id_mismatch
	d3 := newStreamDB(t)
	seedAgent(t, d3, "agent-3", "cert-3", "issued")
	s3 := New(d3, NewRegistry())
	s3.PeerAgentID = func(ctx context.Context) (string, error) { return "agent-3", nil }
	m3 := newMockStreamServer()
	m3.recvAgentID = "imposter" // Hello claims a different id than the cert SAN
	ack3 := runStream(t, s3, m3).GetHelloAck()
	if ack3 == nil || ack3.Accepted || ack3.RejectReason != "agent_id_mismatch" {
		t.Fatalf("mismatch gate: %+v", ack3)
	}

	// issued + matching Hello -> accepted (stream then idles until recv closes)
	d4 := newStreamDB(t)
	seedAgent(t, d4, "agent-4", "cert-4", "issued")
	s4 := New(d4, NewRegistry())
	s4.PeerAgentID = func(ctx context.Context) (string, error) { return "agent-4", nil }
	m4 := newMockStreamServer()
	m4.recvAgentID = "agent-4"
	ack4 := runStream(t, s4, m4)
	h4 := ack4.GetHelloAck()
	if h4 == nil || !h4.Accepted {
		t.Fatalf("accepted gate: %+v", h4)
	}
	close(m4.recv) // agent hangs up; stream unwinds
}

// TestStreamKickedMessageNotProcessed covers task B (M2.1.2-A.1): after Kick
// fires, the select may still hand the msgCh branch — the kicked-check must
// terminate the stream instead of processing another protected message.
func TestStreamKickedMessageNotProcessed(t *testing.T) {
	d := newStreamDB(t)
	seedAgent(t, d, "agent-k", "cert-k", "issued")
	s := New(d, NewRegistry())
	s.PeerAgentID = func(ctx context.Context) (string, error) { return "agent-k", nil }
	m := newMockStreamServer()
	m.recvAgentID = "agent-k"

	done := make(chan error, 1)
	go func() { done <- s.Stream(m) }()
	m.recv <- helloMsg("agent-k") // Hello accepted -> registered
	ack := <-m.sent
	if h := ack.GetHelloAck(); h == nil || !h.Accepted {
		t.Fatalf("hello not accepted: %+v", ack)
	}

	// Kick, then race a message into the loop.
	s.reg.Kick("agent-k")
	m.recv <- &vespercv1.AgentMessage{Payload: &vespercv1.AgentMessage_Heartbeat{
		Heartbeat: &vespercv1.Heartbeat{},
	}}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("kicked stream kept running after a raced message")
	}
}

// TestStreamReplacedUnwinds covers task B6 (M2.1.2-A.1): a second stream for
// the same agent replaces the handle and closes the stale send channel — the
// stale stream must unwind instead of lingering.
func TestStreamReplacedUnwinds(t *testing.T) {
	d := newStreamDB(t)
	seedAgent(t, d, "agent-r", "cert-r", "issued")
	s := New(d, NewRegistry())
	s.PeerAgentID = func(ctx context.Context) (string, error) { return "agent-r", nil }

	m1 := newMockStreamServer()
	m1.recvAgentID = "agent-r"
	done1 := make(chan error, 1)
	go func() { done1 <- s.Stream(m1) }()
	m1.recv <- helloMsg("agent-r")
	<-m1.sent // helloAck

	m2 := newMockStreamServer()
	m2.recvAgentID = "agent-r"
	done2 := make(chan error, 1)
	go func() { done2 <- s.Stream(m2) }()
	m2.recv <- helloMsg("agent-r")

	select {
	case err := <-done1:
		if err != nil {
			t.Fatalf("stale stream error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stale stream not unwound after replacement")
	}

	select {
	case err := <-done2:
		t.Fatalf("new stream ended too: %v", err)
	case <-time.After(300 * time.Millisecond):
		// New stream stays up (blocks on Recv).
	}
	close(m2.recv)
	<-done2
}
