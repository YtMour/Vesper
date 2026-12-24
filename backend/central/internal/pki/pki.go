// Package pki is the central certificate authority surface (ADR-0002):
// self-signed ECDSA P-256 CA, per-agent client certificate issuance with
// SAN URI vesper://agent/<agent_id>, CSR parsing, fingerprinting.
//
// CA material lives in the PKI dir (/etc/vesper/pki/ca.crt + ca.key 0600);
// the key never leaves central. Leaf validity: 90d default.
package pki

import (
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
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// CAValidity is the self-signed CA lifetime (10y).
	CAValidity = 10 * 365 * 24 * time.Hour
	// LeafValidity is the default agent certificate lifetime (90d, ADR-0002).
	LeafValidity = 90 * 24 * time.Hour
	// SANURIPrefix is the agent identity SAN URI scheme.
	SANURIPrefix = "vesper://agent/"
	// NotBeforeSkew absorbs clock skew on issuance.
	NotBeforeSkew = 5 * time.Minute
)

// CA is a loaded or freshly generated signing authority.
type CA struct {
	Cert    *x509.Certificate
	PrivKey *ecdsa.PrivateKey
	CertPEM []byte
	Signer  *x509.Certificate // template used for signing
	Serial  *big.Int          // monotonic-ish serial counter source
}

// GenerateCA creates a fresh self-signed ECDSA P-256 CA.
func GenerateCA() (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ca key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Vesper Agent CA", Organization: []string{"Vesper"}},
		NotBefore:             now.Add(-NotBeforeSkew),
		NotAfter:              now.Add(CAValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("create ca cert: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse ca cert: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return &CA{Cert: cert, PrivKey: key, CertPEM: certPEM, Signer: tmpl}, nil
}

// LoadCA reads ca.crt + ca.key from dir.
func LoadCA(dir string) (*CA, error) {
	certPEM, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if err != nil {
		return nil, fmt.Errorf("read ca.crt: %w", err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, "ca.key"))
	if err != nil {
		return nil, fmt.Errorf("read ca.key: %w", err)
	}
	blk, _ := pem.Decode(certPEM)
	if blk == nil {
		return nil, fmt.Errorf("ca.crt: bad pem")
	}
	cert, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse ca cert: %w", err)
	}
	kblk, _ := pem.Decode(keyPEM)
	if kblk == nil {
		return nil, fmt.Errorf("ca.key: bad pem")
	}
	parsed, err := x509.ParseECPrivateKey(kblk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse ca key: %w", err)
	}
	return &CA{
		Cert:    cert,
		PrivKey: parsed,
		CertPEM: certPEM,
		Signer: &x509.Certificate{
			SerialNumber: cert.SerialNumber,
			Subject:      cert.Subject,

			BasicConstraintsValid: true,
			IsCA:                  true,
		},
	}, nil
}

// SaveCA writes ca.crt (0644) + ca.key (0600) into dir.
func SaveCA(dir string, ca *CA) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(ca.PrivKey)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "ca.crt"), ca.CertPEM, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "ca.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600)
}

// EnsureCA loads the CA from dir, generating and saving it on first boot.
func EnsureCA(dir string) (*CA, bool, error) {
	if _, err := os.Stat(filepath.Join(dir, "ca.crt")); err == nil {
		ca, err := LoadCA(dir)
		return ca, false, err
	}
	ca, err := GenerateCA()
	if err != nil {
		return nil, false, err
	}
	if err := SaveCA(dir, ca); err != nil {
		return nil, false, err
	}
	return ca, true, nil
}

// LeafBundle is an issued agent certificate.
type LeafBundle struct {
	CertPEM     []byte // leaf only
	CertDER     []byte
	Serial      string // hex
	Fingerprint string // sha256 hex of leaf DER
	NotAfter    time.Time
}

// IssueAgent signs a client certificate for agentID with the given public key.
func (ca *CA) IssueAgent(agentID string, pub *ecdsa.PublicKey, ttl time.Duration) (*LeafBundle, error) {
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	sanURI := SANURIPrefix + agentID
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "vesper-agent-" + agentID, Organization: []string{"Vesper"}},
		NotBefore:    now.Add(-NotBeforeSkew),
		NotAfter:     now.Add(ttl),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		URIs:         parseURIs(sanURI),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, pub, ca.PrivKey)
	if err != nil {
		return nil, fmt.Errorf("sign leaf: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &LeafBundle{
		CertPEM:     pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		CertDER:     der,
		Serial:      fmt.Sprintf("%X", serial),
		Fingerprint: Fingerprint(der),
		NotAfter:    cert.NotAfter,
	}, nil
}

// ParseCSR decodes PEM or DER CSR bytes.
func ParseCSR(pemOrDER []byte) (*x509.CertificateRequest, error) {
	der := pemOrDER
	if blk, _ := pem.Decode(pemOrDER); blk != nil {
		der = blk.Bytes
	}
	req, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil, fmt.Errorf("parse csr: %w", err)
	}
	if err := req.CheckSignature(); err != nil {
		return nil, fmt.Errorf("csr signature: %w", err)
	}
	return req, nil
}

// AgentIDFromCSR extracts the agent id from the SAN URI vesper://agent/<id>.
// Returns "" when the CSR carries no such URI (first enroll: central assigns).
func AgentIDFromCSR(req *x509.CertificateRequest) string {
	for _, u := range req.URIs {
		if rest, ok := strings.CutPrefix(u.String(), SANURIPrefix); ok && rest != "" {
			return rest
		}
	}
	return ""
}

// Fingerprint returns the lowercase sha256 hex of a DER certificate.
func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// GenerateCSR builds a CSR with the given SAN URI (empty = no SAN).
// Returns CSR PEM + the private key (caller persists at 0600).
func GenerateCSR(sanURI string) (csrPEM []byte, key *ecdsa.PrivateKey, err error) {
	key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "vesper-agent"},
	}
	if sanURI != "" {
		tmpl.URIs = parseURIs(sanURI)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), key, nil
}

// EncodeKeyPKCS8 returns the PKCS#8 PEM of an EC private key.
func EncodeKeyPKCS8(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func parseURIs(s string) []*url.URL {
	u, err := url.Parse(s)
	if err != nil {
		return nil
	}
	return []*url.URL{u}
}

// EnsureServerLeaf loads or generates the gRPC server certificate
// (server.crt / server.key in the PKI dir), signed by the CA with the
// given DNS names and IPs. Returns a tls.Certificate ready for grpc creds.
func EnsureServerLeaf(dir string, ca *CA, dnsNames []string, ips []net.IP) (tls.Certificate, error) {
	certPath := filepath.Join(dir, "server.crt")
	keyPath := filepath.Join(dir, "server.key")
	if _, err := os.Stat(certPath); err == nil {
		leaf, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err == nil {
			if leafCoversSANs(&leaf, dnsNames, ips) {
				return leaf, nil // SAN set covered: no reissue on every start (F2)
			}
			// SAN mismatch (M2.1.2 task B): the on-disk leaf does not cover
			// the configured set — reissue atomically below. Only the server
			// leaf is touched; the CA and agent certs are never rewritten.
			ipStrs := make([]string, 0, len(ips))
			for _, ip := range ips {
				ipStrs = append(ipStrs, ip.String())
			}
			slog.Info("server leaf SAN mismatch — reissuing",
				"dns_names", dnsNames, "ips", ipStrs)
		}
		// Corrupt pair: regenerate below.
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "vesper-central", Organization: []string{"Vesper"}},
		NotBefore:    now.Add(-NotBeforeSkew),
		NotAfter:     now.Add(LeafValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dnsNames,
	}
	tmpl.IPAddresses = append(tmpl.IPAddresses, ips...)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Cert, &key.PublicKey, ca.PrivKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return tls.Certificate{}, err
	}
	// Atomic install (M2.1.2 task B): write temp pair, verify the pair loads
	// together (cert/key mismatch guard), back up the old pair as .prev for
	// rollback, then rename both into place. EnsureServerLeaf runs before the
	// listener starts, so there is no concurrent reader during the rename.
	certTmp, keyTmp := certPath+".new", keyPath+".new"
	if err := os.WriteFile(certTmp, certPEM, 0o644); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(keyTmp, keyPEM, 0o600); err != nil {
		_ = os.Remove(certTmp)
		return tls.Certificate{}, err
	}
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		_ = os.Remove(certTmp)
		_ = os.Remove(keyTmp)
		return tls.Certificate{}, fmt.Errorf("server leaf pair: %w", err)
	}
	backupPrevious(certPath)
	backupPrevious(keyPath)
	if err := os.Rename(certTmp, certPath); err != nil {
		_ = os.Remove(certTmp)
		return tls.Certificate{}, err
	}
	if err := os.Rename(keyTmp, keyPath); err != nil {
		_ = os.Remove(keyTmp)
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}

// backupPrevious moves an existing file aside as <path>.prev (rollback copy);
// a previous .prev is replaced. Best effort: a failed backup never blocks the
// reissue (the new pair is already verified on disk).
func backupPrevious(path string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	_ = os.Remove(path + ".prev")
	_ = os.Rename(path, path+".prev")
}

// leafCoversSANs reports whether the leaf certificate's SAN set is a superset
// of the requested DNS names and IP addresses. Used to skip reissuance when
// nothing changed between starts (task B requirement 3).
func leafCoversSANs(leaf *tls.Certificate, dnsNames []string, ips []net.IP) bool {
	if len(leaf.Certificate) == 0 {
		return false
	}
	cert, err := x509.ParseCertificate(leaf.Certificate[0])
	if err != nil {
		return false
	}
	haveDNS := make(map[string]bool, len(cert.DNSNames))
	for _, d := range cert.DNSNames {
		haveDNS[d] = true
	}
	for _, d := range dnsNames {
		if !haveDNS[d] {
			return false
		}
	}
	haveIP := make(map[string]bool, len(cert.IPAddresses))
	for _, ip := range cert.IPAddresses {
		haveIP[ip.String()] = true
	}
	for _, ip := range ips {
		if !haveIP[ip.String()] {
			return false
		}
	}
	return true
}

func randomSerial() (*big.Int, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	b[0] &= 0x7f // positive
	return new(big.Int).SetBytes(b), nil
}
