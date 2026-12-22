// Package store opens the three agent SQLite databases (ADR-0003,
// DATABASE_DESIGN §8):
//
//	vesper.db  — identity (agent_id, fingerprint), config, op journal,
//	             idempotency records, inventory cache.
//	task.db    — task state mirror, steps, recovery checkpoints.
//	metrics.db — sample ring buffer + upload cursor.
//
// Driver: modernc.org/sqlite (pure Go, CGO_ENABLED=0). Migrations are
// append-only arrays applied via schema_migrations; every DB runs WAL.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go sqlite driver
)

// Stores holds the three database handles.
type Stores struct {
	Vesper  *sql.DB // identity + journal + idempotency
	Task    *sql.DB // task mirror + checkpoints
	Metrics *sql.DB // ring buffer + upload cursor
}

// Close closes all three handles.
func (s *Stores) Close() error {
	var firstErr error
	for _, db := range []*sql.DB{s.Vesper, s.Task, s.Metrics} {
		if db == nil {
			continue
		}
		if err := db.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Open opens (creating if needed) the three databases under dir and applies
// migrations. dir is created if missing.
func Open(dir string) (*Stores, error) {
	if err := mkdirAll(dir); err != nil {
		return nil, err
	}
	s := &Stores{}
	var err error
	if s.Vesper, err = openOne(dir, "vesper.db", vesperMigrations); err != nil {
		return nil, fmt.Errorf("vesper.db: %w", err)
	}
	if s.Task, err = openOne(dir, "task.db", taskMigrations); err != nil {
		return nil, fmt.Errorf("task.db: %w", err)
	}
	if s.Metrics, err = openOne(dir, "metrics.db", metricsMigrations); err != nil {
		return nil, fmt.Errorf("metrics.db: %w", err)
	}
	return s, nil
}

func openOne(dir, name string, migrations []string) (*sql.DB, error) {
	dsn := filepath.Join(dir, name) + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	db.SetMaxOpenConns(1) // WAL + single writer discipline
	db.SetMaxIdleConns(1)
	if err := migrate(db, migrations); err != nil {
		_ = db.Close() // migrate error is the one worth reporting
		return nil, fmt.Errorf("migrate %s: %w", name, err)
	}
	return db, nil
}

// migrate applies append-only migrations tracked in schema_migrations.
func migrate(db *sql.DB, migrations []string) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`); err != nil {
		return err
	}
	var cur int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&cur); err != nil {
		return err
	}
	for i, m := range migrations {
		ver := i + 1
		if ver <= cur {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(m); err != nil {
			_ = tx.Rollback() // exec error is the one worth reporting
			return fmt.Errorf("migration v%d: %w", ver, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version) VALUES (?)`, ver); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// --- vesper.db: identity + journal + idempotency (DATABASE_DESIGN §8) ------

var vesperMigrations = []string{
	`CREATE TABLE meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	// Op journal: one row per journal event; id is the journal_seq coordinate.
	`CREATE TABLE journal (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id         TEXT NOT NULL,
		op              TEXT NOT NULL,
		idempotency_key TEXT NOT NULL,
		state           TEXT NOT NULL,
		error           TEXT NOT NULL DEFAULT '',
		reject_reason   TEXT NOT NULL DEFAULT '',
		correlation_id  TEXT NOT NULL DEFAULT '',
		ts              TEXT NOT NULL DEFAULT (datetime('now'))
	)`,
	`CREATE INDEX idx_journal_task ON journal(task_id)`,
	// Idempotency records: unique key, replay returns the stored task_id.
	`CREATE TABLE idempotency (
		idempotency_key TEXT PRIMARY KEY,
		task_id         TEXT NOT NULL,
		created_at      TEXT NOT NULL DEFAULT (datetime('now'))
	)`,
}

// --- task.db: task mirror + steps + checkpoints ------------------------------

var taskMigrations = []string{
	`CREATE TABLE tasks (
		task_id         TEXT PRIMARY KEY,
		op              TEXT NOT NULL,
		params          TEXT NOT NULL DEFAULT '{}',
		status          TEXT NOT NULL DEFAULT 'pending',
		idempotency_key TEXT NOT NULL DEFAULT '',
		correlation_id  TEXT NOT NULL DEFAULT '',
		run_as          TEXT NOT NULL DEFAULT 'agent',
		error           TEXT NOT NULL DEFAULT '',
		duration_ms     INTEGER NOT NULL DEFAULT 0,
		created_at      TEXT NOT NULL DEFAULT (datetime('now')),
		finished_at     TEXT
	)`,
	`CREATE TABLE task_steps (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id  TEXT NOT NULL,
		seq      INTEGER NOT NULL,
		name     TEXT NOT NULL,
		status   TEXT NOT NULL DEFAULT 'pending',
		error    TEXT NOT NULL DEFAULT '',
		ts       TEXT NOT NULL DEFAULT (datetime('now'))
	)`,
	`CREATE INDEX idx_task_steps_task ON task_steps(task_id)`,
	// Recovery checkpoint: reconcile position + state.
	`CREATE TABLE checkpoint (
		id            INTEGER PRIMARY KEY CHECK (id = 1),
		journal_seq   INTEGER NOT NULL DEFAULT 0,
		reconcile_at  TEXT,
		updated_at    TEXT NOT NULL DEFAULT (datetime('now'))
	)`,
}

// --- metrics.db: ring buffer + upload cursor ---------------------------------

var metricsMigrations = []string{
	// Ring buffer: capped by the retention sweep (delete ts < cutoff).
	`CREATE TABLE samples (
		server_id TEXT NOT NULL DEFAULT '',
		metric    TEXT NOT NULL,
		labels    TEXT NOT NULL DEFAULT '{}',
		ts        INTEGER NOT NULL,
		value     REAL NOT NULL
	)`,
	`CREATE INDEX idx_samples_ts ON samples(ts)`,
	// Upload cursor: batch_seq coordinate + high-water ts.
	`CREATE TABLE upload_cursor (
		id         INTEGER PRIMARY KEY CHECK (id = 1),
		batch_seq  INTEGER NOT NULL DEFAULT 0,
		last_ts    INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`,
	`CREATE TABLE buffer_meta (
		id           INTEGER PRIMARY KEY CHECK (id = 1),
		dropped_rows INTEGER NOT NULL DEFAULT 0
	)`,
}

func mkdirAll(dir string) error {
	return os.MkdirAll(dir, 0o750)
}

// MetaGet reads one row from the meta key/value table (empty string when
// absent — e.g. before enrollment).
func (s *Stores) MetaGet(key string) (string, error) {
	var v string
	err := s.Vesper.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// MetaSet upserts one meta row.
func (s *Stores) MetaSet(key, value string) error {
	_, err := s.Vesper.Exec(
		`INSERT INTO meta (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		key, value)
	return err
}
