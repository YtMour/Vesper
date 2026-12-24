// Package config loads central configuration.
//
// Precedence: flags > VESPER_* env vars > defaults. YAML config file lands
// with the deployment commit; env-only keeps the skeleton hermetic.
package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Config is the central runtime configuration.
type Config struct {
	// RESTAddr is the Gin HTTP listen address (web API + SSE + health).
	RESTAddr string
	// GRPCAddr is the gRPC control-plane listen address (AgentService,
	// EnrollmentService). Agent dials out to this. Default ":8443" (all
	// interfaces); loopback-only deployment sets "127.0.0.1:8443" — both
	// keep working, the bind address is pure configuration (M2.1.2 task A).
	GRPCAddr string
	// GrpcPublicSAN lists extra IP/DNS SANs added to the central server leaf
	// (VESPER_GRPC_PUBLIC_SAN, comma separated) so remote agents can verify
	// the server certificate when they dial a public address (task B / F1).
	// Empty = legacy behaviour (localhost + hostname + loopback IPs only).
	GrpcPublicSAN []string
	// PGDSN is the PostgreSQL connection string.
	PGDSN string
	// MasterKeyFile is the envelope-encryption master key path
	// (/etc/vesper/pki/master.key) or empty to read VESPER_MASTER_KEY env.
	MasterKeyFile string
	// PKIDir holds the CA + server leaf (ca.crt/ca.key/server.crt/server.key).
	PKIDir string
	// LogLevel: debug|info|warn|error.
	LogLevel string

	// SessionTTL is the web session lifetime (default 12h).
	SessionTTL time.Duration
	// AdminName/AdminPassword bootstrap the first owner account when no
	// user exists (default admin/admin with a warning log).
	AdminName     string
	AdminPassword string
	// MetricsRetention is the metric_samples retention window (default 48h).
	MetricsRetention time.Duration
	// AuditRetention is the audit_logs hot retention (default 180d).
	AuditRetention time.Duration
	// EnrollmentTokenTTL is the one-shot enrollment token TTL (default 10min).
	EnrollmentTokenTTL time.Duration
}

// Default returns the default configuration.
func Default() Config {
	return Config{
		RESTAddr:           ":8080",
		GRPCAddr:           ":8443",
		PGDSN:              "postgres://vesper:vesper@127.0.0.1:5432/vesper?sslmode=disable",
		MasterKeyFile:      "/etc/vesper/pki/master.key",
		PKIDir:             "/etc/vesper/pki",
		LogLevel:           "info",
		SessionTTL:         12 * time.Hour,
		MetricsRetention:   48 * time.Hour,
		AuditRetention:     180 * 24 * time.Hour,
		EnrollmentTokenTTL: 10 * time.Minute,
	}
}

// Load builds the configuration from env vars over defaults.
func Load() (Config, error) {
	c := Default()

	c.RESTAddr = envStr("VESPER_REST_ADDR", c.RESTAddr)
	c.GRPCAddr = envStr("VESPER_GRPC_ADDR", c.GRPCAddr)
	// M2.1.2 task B: extra server-leaf SANs (comma separated IPs/DNS names)
	// so remote agents can verify central when dialing a public address.
	if v := strings.TrimSpace(os.Getenv("VESPER_GRPC_PUBLIC_SAN")); v != "" {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				c.GrpcPublicSAN = append(c.GrpcPublicSAN, part)
			}
		}
	}
	c.PGDSN = envStr("VESPER_PG_DSN", c.PGDSN)
	c.MasterKeyFile = envStr("VESPER_MASTER_KEY_FILE", c.MasterKeyFile)
	c.PKIDir = envStr("VESPER_PKI_DIR", c.PKIDir)
	c.LogLevel = envStr("VESPER_LOG_LEVEL", c.LogLevel)
	c.AdminName = envStr("VESPER_ADMIN_NAME", c.AdminName)
	c.AdminPassword = envStr("VESPER_ADMIN_PASSWORD", c.AdminPassword)

	var err error
	if c.SessionTTL, err = envDur("VESPER_SESSION_TTL", c.SessionTTL); err != nil {
		return c, fmt.Errorf("session ttl: %w", err)
	}
	if c.MetricsRetention, err = envDur("VESPER_METRICS_RETENTION", c.MetricsRetention); err != nil {
		return c, fmt.Errorf("metrics retention: %w", err)
	}
	if c.AuditRetention, err = envDur("VESPER_AUDIT_RETENTION", c.AuditRetention); err != nil {
		return c, fmt.Errorf("audit retention: %w", err)
	}
	if c.EnrollmentTokenTTL, err = envDur("VESPER_ENROLLMENT_TOKEN_TTL", c.EnrollmentTokenTTL); err != nil {
		return c, fmt.Errorf("enrollment token ttl: %w", err)
	}

	if c.PGDSN == "" {
		return c, fmt.Errorf("pg dsn is required")
	}
	return c, nil
}

func envStr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// envDur parses a Go duration (e.g. "48h", "10m").
func envDur(key string, def time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def, fmt.Errorf("parse %s=%q: %w", key, v, err)
	}
	return d, nil
}
