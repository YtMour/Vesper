package pki

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// TestEnsureServerLeafSANReconciliation covers M2.1.2 task B / finding F2:
// the server leaf is issued once, reused when the SAN set is covered, and
// reissued atomically (with a .prev rollback copy) when a configured SAN is
// missing. The CA and agent certs are never touched.
func TestEnsureServerLeafSANReconciliation(t *testing.T) {
	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("generate ca: %v", err)
	}
	dir := t.TempDir()
	certPath := filepath.Join(dir, "server.crt")
	keyPath := filepath.Join(dir, "server.key")

	dns := []string{"localhost"}
	ips := []net.IP{{127, 0, 0, 1}}

	// 1. First call issues.
	leaf1, err := EnsureServerLeaf(dir, ca, dns, ips)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	serial1 := leafSerial(t, leaf1)
	if _, err := os.Stat(certPath); err != nil {
		t.Fatalf("cert missing: %v", err)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("key missing: %v", err)
	}

	// 2. Identical SAN set: no reissue (no serial change, no .prev).
	leaf2, err := EnsureServerLeaf(dir, ca, dns, ips)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if leafSerial(t, leaf2) != serial1 {
		t.Fatal("reissued on identical SAN set")
	}
	if _, err := os.Stat(certPath + ".prev"); !os.IsNotExist(err) {
		t.Fatal(".prev created without a reissue")
	}

	// 3. Extended set (public IP + domain): reissue covering both.
	pubIP := net.ParseIP("147.125.241.159")
	leaf3, err := EnsureServerLeaf(dir, ca, append(append([]string{}, dns...), "agent.example.com"), append(append([]net.IP{}, ips...), pubIP))
	if err != nil {
		t.Fatalf("reissue: %v", err)
	}
	serial3 := leafSerial(t, leaf3)
	if serial3 == serial1 {
		t.Fatal("no reissue on SAN mismatch")
	}
	x509c, err := x509.ParseCertificate(leaf3.Certificate[0])
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	haveDNS, haveIP := false, false
	for _, d := range x509c.DNSNames {
		if d == "agent.example.com" {
			haveDNS = true
		}
	}
	for _, ip := range x509c.IPAddresses {
		if ip.Equal(pubIP) {
			haveIP = true
		}
	}
	if !haveDNS || !haveIP {
		t.Fatalf("reissued leaf missing SANs: dns=%v ips=%v", x509c.DNSNames, x509c.IPAddresses)
	}

	// 4. Rollback copy: .prev holds the previous serial, pair loads.
	prevPEM, err := os.ReadFile(certPath + ".prev")
	if err != nil {
		t.Fatalf("prev cert missing: %v", err)
	}
	prevLeaf, err := tls.X509KeyPair(prevPEM, mustRead(t, filepath.Join(keyPath+".prev")))
	if err != nil {
		t.Fatalf("prev pair: %v", err)
	}
	if leafSerial(t, prevLeaf) != serial1 {
		t.Fatal(".prev is not the previous certificate")
	}

	// 5. Covered set again: no further reissue.
	leaf5, err := EnsureServerLeaf(dir, ca, append(append([]string{}, dns...), "agent.example.com"), append(append([]net.IP{}, ips...), pubIP))
	if err != nil {
		t.Fatalf("reload covered: %v", err)
	}
	if leafSerial(t, leaf5) != serial3 {
		t.Fatal("reissued on covered SAN set")
	}

	// 6. CA untouched: ca files never appear in the dir listing rewrite.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() == "ca.crt" || e.Name() == "ca.key" {
			t.Fatal("CA files written into the leaf dir by EnsureServerLeaf")
		}
	}
}

func leafSerial(t *testing.T, leaf tls.Certificate) string {
	t.Helper()
	cert, err := x509.ParseCertificate(leaf.Certificate[0])
	if err != nil {
		t.Fatalf("parse leaf: %v", err)
	}
	return cert.SerialNumber.String()
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}
