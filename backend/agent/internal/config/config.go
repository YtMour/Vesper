// Package config loads agent configuration.
//
// Precedence: flags > VESPER_AGENT_* env > defaults. The config file
// (/etc/vesper/agent.yml) lands with the installer commit.
package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Config is the agent runtime configuration.
type Config struct {
	// DataDir holds the three SQLite databases and the agent key material.
	DataDir string
	// CentralAddr is the gRPC control-plane address the agent dials out to.
	CentralAddr string
	// CentralCAFile is the CA certificate used to verify central (mTLS).
	CentralCAFile string
	// CertFile/KeyFile are the agent client certificate/key (issued at
	// enrollment; SAN URI vesper://agent/<agent_id>).
	CertFile string
	KeyFile  string
	// RootdSock is the privileged helper UDS path (ADR-0011).
	RootdSock string
	// RootdAuditDir is rootd's JSONL audit directory (the agent tailer
	// forwards it to central).
	RootdAuditDir string
	// HeartbeatInterval is the heartbeat pulse period (default 30s).
	HeartbeatInterval time.Duration
	// MetricsInterval is the sample collection period (default 30s).
	MetricsInterval time.Duration
	// MetricsBatchInterval is the flush period (default 30s).
	MetricsBatchInterval time.Duration
	// LogLevel: debug|info|warn|error.
	LogLevel string
}

// Default returns the default configuration (Linux layout).
func Default() Config {
	return Config{
		DataDir:              "/var/lib/vesper-agent",
		CentralAddr:          "127.0.0.1:8443",
		CentralCAFile:        "/etc/vesper/agent/ca.pem",
		CertFile:             "/etc/vesper/agent/agent.pem",
		KeyFile:              "/etc/vesper/agent/agent.key",
		RootdSock:            "/run/vesper/root.sock",
		RootdAuditDir:        "/var/lib/vesper/rootd/audit",
		HeartbeatInterval:    30 * time.Second,
		MetricsInterval:      30 * time.Second,
		MetricsBatchInterval: 30 * time.Second,
		LogLevel:             "info",
	}
}

// Load builds the configuration from env vars over defaults.
func Load() (Config, error) {
	c := Default()
	c.DataDir = envStr("VESPER_AGENT_DATA_DIR", c.DataDir)
	c.CentralAddr = envStr("VESPER_AGENT_CENTRAL_ADDR", c.CentralAddr)
	c.CentralCAFile = envStr("VESPER_AGENT_CENTRAL_CA", c.CentralCAFile)
	c.CertFile = envStr("VESPER_AGENT_CERT", c.CertFile)
	c.KeyFile = envStr("VESPER_AGENT_KEY", c.KeyFile)
	// rootd fields accept both namings: VESPER_AGENT_ROOTD_* (agent.env,
	// serve mode) wins; VESPER_ROOTD_* (rootd.env, the rootd process
	// itself) is the fallback — D11 keeps one binary with two env files.
	c.RootdSock = envStr("VESPER_AGENT_ROOTD_SOCK", envStr("VESPER_ROOTD_SOCK", c.RootdSock))
	c.RootdAuditDir = envStr("VESPER_AGENT_ROOTD_AUDIT_DIR", envStr("VESPER_ROOTD_AUDIT_DIR", c.RootdAuditDir))

	var err error
	if c.HeartbeatInterval, err = envDur("VESPER_AGENT_HEARTBEAT_INTERVAL", c.HeartbeatInterval); err != nil {
		return c, fmt.Errorf("heartbeat interval: %w", err)
	}
	if c.MetricsInterval, err = envDur("VESPER_AGENT_METRICS_INTERVAL", c.MetricsInterval); err != nil {
		return c, fmt.Errorf("metrics interval: %w", err)
	}
	if c.MetricsBatchInterval, err = envDur("VESPER_AGENT_METRICS_BATCH_INTERVAL", c.MetricsBatchInterval); err != nil {
		return c, fmt.Errorf("metrics batch interval: %w", err)
	}
	c.LogLevel = envStr("VESPER_AGENT_LOG_LEVEL", c.LogLevel)
	return c, nil
}

func envStr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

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
