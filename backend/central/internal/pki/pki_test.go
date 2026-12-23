package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestGenerateLoadSaveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	ca, created, err := EnsureCA(dir)
	if err != nil {
		t.Fatalf("ensure ca: %v", err)
	}
	if !created {
		t.Fatal("expected fresh CA")
	}
	if !ca.Cert.IsCA {
		t.Error("CA cert missing IsCA")
	}
	// Second call loads, does not regenerate.
	ca2, created2, err := EnsureCA(dir)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if created2 {
		t.Error("second EnsureCA should load")
	}
	if !strings.EqualFold(ca2.Cert.Subject.CommonName, "Vesper Agent CA") {
		t.Errorf("subject: %q", ca2.Cert.Subject.CommonName)
	}
	// Key file is 0600 (unix only: NTFS synthesizes modes from the read-only
	// attribute, so Windows reports 0666 for any writable file).
	if runtime.GOOS != "windows" {
		st, err := statMode(dir + "/ca.key")
		if err != nil {
			t.Fatal(err)
		}
		if st&0o777 != 0o600 {
			t.Errorf("ca.key mode: %o", st&0o777)
		}
	}
	_ = ca2
}

func TestIssueAgentSANAndChain(t *testing.T) {
	dir := t.TempDir()
	ca, _, err := EnsureCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	agentID := "019b6f00-0000-7000-8000-aaaaaaaa1234"
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := ca.IssueAgent(agentID, &key.PublicKey, 90*24*time.Hour)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	cert, err := x509.ParseCertificate(bundle.CertDER)
	if err != nil {
		t.Fatal(err)
	}
	// SAN URI present and correct.
	want := SANURIPrefix + agentID
	found := false
	for _, u := range cert.URIs {
		if u.String() == want {
			found = true
		}
	}
	if !found {
		t.Errorf("SAN URI %q not in %v", want, cert.URIs)
	}
	// ClientAuth EKU.
	if len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Errorf("EKU: %v", cert.ExtKeyUsage)
	}
	// Chain verifies against CA.
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Errorf("verify: %v", err)
	}
	// 90d validity window (±skew).
	d := time.Until(cert.NotAfter)
	if d < 89*24*time.Hour || d > 91*24*time.Hour {
		t.Errorf("validity: %v", d)
	}
	// Fingerprint stable + serial hex.
	if bundle.Fingerprint != Fingerprint(bundle.CertDER) {
		t.Error("fingerprint mismatch")
	}
	// Serial is 16 random bytes with the sign bit cleared — 32 hex chars
	// UNLESS the leading byte collapses to a value whose hex is shorter
	// (first nibble < 8 after masking → 31 chars). Assert the bound, not
	// the exact width: CI run 51302726872 caught the 31-char shape.
	if len(bundle.Serial) == 0 || len(bundle.Serial) > 32 {
		t.Errorf("serial: %q", bundle.Serial)
	}
}

func TestCSRGenerateParseAgentID(t *testing.T) {
	agentID := "019b6f00-0000-7000-8000-bbbbbbbb5678"
	csrPEM, key, err := GenerateCSR(SANURIPrefix + agentID)
	if err != nil {
		t.Fatal(err)
	}
	if key.Curve != elliptic.P256() {
		t.Error("csr key not P-256")
	}
	req, err := ParseCSR(csrPEM)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := AgentIDFromCSR(req)
	if got != agentID {
		t.Errorf("agent id: got %q want %q", got, agentID)
	}
	// Empty SAN -> "" (central assigns).
	csrPEM2, _, err := GenerateCSR("")
	if err != nil {
		t.Fatal(err)
	}
	req2, err := ParseCSR(csrPEM2)
	if err != nil {
		t.Fatal(err)
	}
	if AgentIDFromCSR(req2) != "" {
		t.Error("expected empty agent id for SAN-less CSR")
	}
}

func TestParseCSRBadInput(t *testing.T) {
	if _, err := ParseCSR([]byte("garbage")); err == nil {
		t.Error("expected error for garbage CSR")
	}
}

func statMode(path string) (uint32, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return uint32(fi.Mode()), nil
}

// TestCAFileRoundTripVerify reproduces the E2E path: generate CA to disk,
// reload from disk, sign a server leaf, and verify it from the agent side.
func TestCAFileRoundTripVerify(t *testing.T) {
	dir := t.TempDir()
	ca, _, err := EnsureCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Reload exactly like a central restart does.
	ca2, err := LoadCA(dir)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !ca2.Cert.Equal(ca.Cert) {
		t.Fatal("reloaded cert differs")
	}
	// Public-key equality: the reloaded EC key covers the same curve point
	// (PrivateKey.D is deprecated in go1.26; the cert check above pins the CA).
	if !ca2.PrivKey.PublicKey.Equal(&ca.PrivKey.PublicKey) {
		t.Fatal("reloaded key differs")
	}
	// Agent-side key + server leaf signed by the RELOADED CA.
	agentKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := ca2.IssueAgent("agent-rt", &agentKey.PublicKey, LeafValidity)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(bundle.CertDER)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	caPEM, err := os.ReadFile(dir + "/ca.crt")
	if err != nil {
		t.Fatal(err)
	}
	pool.AppendCertsFromPEM(caPEM)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatalf("leaf verify: %v", err)
	}
	// Server leaf via the same file path.
	_, err = EnsureServerLeaf(dir, ca2, []string{"localhost"}, nil)
	if err != nil {
		t.Fatalf("server leaf: %v", err)
	}
	srvCert, err := tls.LoadX509KeyPair(dir+"/server.crt", dir+"/server.key")
	if err != nil {
		t.Fatalf("load server pair: %v", err)
	}
	srvX509, err := x509.ParseCertificate(srvCert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srvX509.Verify(x509.VerifyOptions{Roots: pool, DNSName: "localhost"}); err != nil {
		t.Fatalf("server verify: %v", err)
	}
}
