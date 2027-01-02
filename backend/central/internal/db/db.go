// Package db opens the central PostgreSQL connection and runs migrations.
//
// ADR-0003: PostgreSQL + GORM + golang-migrate-style forward migrations.
// Phase 1 skeleton uses GORM AutoMigrate for the schema; partitioned tables
// (metric_samples, audit_logs, task_logs) get their raw DDL in the
// metrics/audit commits. All primary keys are application-generated UUIDv7
// (ADR-0014), transferred as strings on the wire.
package db

import (
	"fmt"
	"log/slog"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Open connects to PostgreSQL and applies migrations.
func Open(dsn string, logLevel slog.Leveler) (*gorm.DB, error) {
	d, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.New(slogWriter{}, logger.Config{
			SlowThreshold:             500 * time.Millisecond,
			LogLevel:                  logger.Warn,
			IgnoreRecordNotFoundError: true,
		}),
	})
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	sqlDB, err := d.DB()
	if err != nil {
		return nil, fmt.Errorf("unwrap sql.DB: %w", err)
	}
	sqlDB.SetMaxOpenConns(25)
	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetConnMaxLifetime(time.Hour)

	if err := Migrate(d); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return d, nil
}

// Migrate applies the Phase 1 schema. Table order matters for FK references.
func Migrate(d *gorm.DB) error {
	models := []any{
		// Identity & permissions (DATABASE_DESIGN §2).
		&User{}, &Role{}, &Permission{}, &UserRole{}, &RolePermission{},
		&ServerGrant{}, &Session{}, &APIKey{},
		// Assets: servers & agents (§3).
		&ServerGroup{}, &Server{}, &Enrollment{}, &AgentCertificate{}, &Agent{},
		// Credentials (§4).
		&Credential{},
		// Tasks (§5).
		&Task{}, &TaskLog{}, &Schedule{}, &TerminalLease{}, &TerminalSession{},
		// Metrics (§6) — P1 raw only; rollups are P2+.
		&MetricSample{},
		// Compose registry + file versions (M2.2, PHASE2_DOCKER_DESIGN A.9).
		&ComposeProject{}, &ComposeFileVersion{},
		// Audit & settings (§7).
		&AuditLog{}, &Setting{},
		// SQL console history (M2.7).
		&SqlQueryHistory{},
		// File shares (M2.16).
		&FileShare{}, &Notification{},
	}
	for _, m := range models {
		if err := d.AutoMigrate(m); err != nil {
			return fmt.Errorf("automigrate %T: %w", m, err)
		}
	}
	// Unique index for rootd audit dedup by source_event_id. Plain (not
	// partial): PG unique indexes allow unlimited NULLs, and ON CONFLICT
	// (source_event_id) inference does not match partial indexes (42P10).
	if err := d.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ux_audit_logs_source_event_id
		ON audit_logs (source_event_id)`).Error; err != nil {
		return fmt.Errorf("audit dedup index: %w", err)
	}
	return nil
}

// slogWriter adapts gorm's logger.Writer interface to slog.
type slogWriter struct{}

func (slogWriter) Print(v ...any)                 { slog.Info(fmt.Sprint(v...)) }
func (slogWriter) Printf(format string, v ...any) { slog.Info(fmt.Sprintf(format, v...)) }
func (slogWriter) Println(v ...any)               { slog.Info(fmt.Sprint(v...)) }
