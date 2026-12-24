package transport

import (
	"crypto/x509"
	"errors"
	"fmt"
	"testing"
)

// TestRejectReason covers task E classification helpers.
func TestRejectReason(t *testing.T) {
	if got := rejectReason(&RejectedError{Reason: "cert_revoked"}); got != "cert_revoked" {
		t.Fatalf("got %q", got)
	}
	wrapped := fmt.Errorf("wrap: %w", &RejectedError{Reason: "cert_superseded"})
	if got := rejectReason(wrapped); got != "cert_superseded" {
		t.Fatalf("wrapped got %q", got)
	}
	if got := rejectReason(errors.New("network")); got != "unknown" {
		t.Fatalf("plain err got %q", got)
	}
}

func TestIsCertExpiredErr(t *testing.T) {
	expired := x509.CertificateInvalidError{Reason: x509.Expired}
	if !isCertExpiredErr(expired) {
		t.Fatal("typed expired not detected")
	}
	if !isCertExpiredErr(fmt.Errorf("tls: %w", expired)) {
		t.Fatal("wrapped typed expired not detected")
	}
	if !isCertExpiredErr(errors.New("remote error: tls: certificate expired")) {
		t.Fatal("textual expired not detected")
	}
	if !isCertExpiredErr(errors.New("certificate has expired")) {
		t.Fatal("textual has-expired not detected")
	}
	notExpired := x509.CertificateInvalidError{Reason: 999} // any non-expired reason
	if isCertExpiredErr(notExpired) {
		t.Fatal("other invalid reason misread as expired")
	}
	if isCertExpiredErr(errors.New("connection reset")) {
		t.Fatal("network error misread as expired")
	}
	if isCertExpiredErr(nil) {
		t.Fatal("nil misread as expired")
	}
}
