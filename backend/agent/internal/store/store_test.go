package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenCreatesThreeDBs(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	for name, db := range map[string]*sql.DB{"vesper": s.Vesper, "task": s.Task, "metrics": s.Metrics} {
		if db == nil {
			t.Fatalf("%s.db: nil handle", name)
		}
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
			t.Fatalf("%s: query migrations: %v", name, err)
		}
		if n == 0 {
			t.Errorf("%s.db: no migrations applied", name)
		}
	}
	// Files exist on disk.
	for _, f := range []string{"vesper.db", "task.db", "metrics.db"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s: stat: %v", f, err)
		}
	}
}

func TestMigrationsIdempotent(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	s.Close()
	s2, err := Open(dir)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer s2.Close()
	var n int
	if err := s2.Vesper.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != len(vesperMigrations) {
		t.Errorf("vesper migrations: got %d, want %d (idempotent re-apply)", n, len(vesperMigrations))
	}
}

func TestMetaAndJournalRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	// meta write/read
	if _, err := s.Vesper.Exec(`INSERT INTO meta(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, "agent_id", "abc-123"); err != nil {
		t.Fatal(err)
	}
	var v string
	if err := s.Vesper.QueryRow(`SELECT value FROM meta WHERE key = 'agent_id'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != "abc-123" {
		t.Errorf("meta: got %q", v)
	}

	// journal insert + seq readback
	res, err := s.Vesper.Exec(`INSERT INTO journal(task_id, op, idempotency_key, state) VALUES (?, ?, ?, ?)`, "t1", "sys.info", "k1", "running")
	if err != nil {
		t.Fatal(err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if seq < 1 {
		t.Errorf("journal seq: got %d", seq)
	}

	// idempotency unique
	if _, err := s.Vesper.Exec(`INSERT INTO idempotency(idempotency_key, task_id) VALUES (?, ?)`, "k1", "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Vesper.Exec(`INSERT INTO idempotency(idempotency_key, task_id) VALUES (?, ?)`, "k1", "t2"); err == nil {
		t.Error("idempotency: duplicate key accepted")
	}
}

func TestCheckpointSingleton(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	if _, err := s.Task.Exec(`INSERT INTO checkpoint(id, journal_seq) VALUES (1, 42)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Task.Exec(`INSERT INTO checkpoint(id, journal_seq) VALUES (1, 43)`); err == nil {
		t.Error("checkpoint: second insert should fail CHECK (id=1) or PK")
	}
}
