package config

import (
	"testing"
	"time"
)

func TestDefault(t *testing.T) {
	c := Default()
	if c.RESTAddr != ":8080" || c.GRPCAddr != ":8443" {
		t.Errorf("listen addrs: got %q/%q", c.RESTAddr, c.GRPCAddr)
	}
	if c.SessionTTL != 12*time.Hour {
		t.Errorf("session ttl: got %v", c.SessionTTL)
	}
	if c.MetricsRetention != 48*time.Hour {
		t.Errorf("metrics retention: got %v", c.MetricsRetention)
	}
	if c.EnrollmentTokenTTL != 10*time.Minute {
		t.Errorf("enrollment ttl: got %v", c.EnrollmentTokenTTL)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	t.Setenv("VESPER_REST_ADDR", "127.0.0.1:9090")
	t.Setenv("VESPER_GRPC_ADDR", "127.0.0.1:9443")
	t.Setenv("VESPER_PG_DSN", "postgres://u:p@h/db")
	t.Setenv("VESPER_SESSION_TTL", "24h")
	t.Setenv("VESPER_METRICS_RETENTION", "72h")

	c, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.RESTAddr != "127.0.0.1:9090" {
		t.Errorf("rest addr: got %q", c.RESTAddr)
	}
	if c.GRPCAddr != "127.0.0.1:9443" {
		t.Errorf("grpc addr: got %q", c.GRPCAddr)
	}
	if c.SessionTTL != 24*time.Hour {
		t.Errorf("session ttl: got %v", c.SessionTTL)
	}
	if c.MetricsRetention != 72*time.Hour {
		t.Errorf("metrics retention: got %v", c.MetricsRetention)
	}
	// Defaults untouched where no env.
	if c.EnrollmentTokenTTL != 10*time.Minute {
		t.Errorf("enrollment ttl default: got %v", c.EnrollmentTokenTTL)
	}
}

func TestLoadBadDuration(t *testing.T) {
	t.Setenv("VESPER_PG_DSN", "postgres://x")
	t.Setenv("VESPER_SESSION_TTL", "not-a-duration")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for bad duration")
	}
}

func TestLoadEmptyEnvFallsBackToDefault(t *testing.T) {
	// Empty/whitespace env values must fall back to defaults, not blank the
	// config out (envStr trims and treats empty as unset).
	t.Setenv("VESPER_PG_DSN", "   ")
	c, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if c.PGDSN != Default().PGDSN {
		t.Errorf("dsn: got %q, want default %q", c.PGDSN, Default().PGDSN)
	}
}
