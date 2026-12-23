package taskengine

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/vesper/vesper/backend/central/internal/controlplane"
	"github.com/vesper/vesper/backend/central/internal/db"
)

// newSweepTestEngine builds an engine on in-memory SQLite with a fresh
// registry. Tasks are inserted directly (bypassing Create) so the sweeper
// tests pin exact status/timestamp combinations.
func newSweepTestEngine(t *testing.T) (*Engine, *gorm.DB) {
	t.Helper()
	gdb, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&db.Task{}, &db.Agent{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	reg := controlplane.NewRegistry()
	e := New(gdb, reg)
	return e, gdb
}

func insertTask(t *testing.T, gdb *gorm.DB, id, status string, deadline, started *time.Time) {
	t.Helper()
	task := db.Task{
		ID: id, Op: "test.op", Status: status,
		ScopeServerID: strPtrP2("srv-1"), IdempotencyKey: "idem-" + id,
		Deadline: deadline, StartedAt: started, DispatchedAt: started,
	}
	if err := gdb.Create(&task).Error; err != nil {
		t.Fatalf("insert task %s: %v", id, err)
	}
}

func strPtrP2(s string) *string { return &s }

// --- marker #12: stale running task sweeper ---------------------------------

// TestSweepStale_OfflineAgentExpired: a no-deadline task running for >24h
// whose agent has NO live stream is reclaimed as swept_stale. Pre-fix: the
// task stayed running forever (sweep step 3 required deadline IS NOT NULL).
func TestSweepStale_OfflineAgentExpired(t *testing.T) {
	e, gdb := newSweepTestEngine(t)
	old := time.Now().Add(-25 * time.Hour)
	insertTask(t, gdb, "task-zombie", "running", nil, &old)

	e.sweepStale(context.Background())

	var task db.Task
	gdb.First(&task, "id = ?", "task-zombie")
	if task.Status != "expired" {
		t.Fatalf("status = %q, want expired", task.Status)
	}
	if task.ErrorCode != "swept_stale" {
		t.Fatalf("error_code = %q, want swept_stale", task.ErrorCode)
	}
	if task.FinishedAt == nil {
		t.Fatal("finished_at not set")
	}
}

// TestSweepStale_LiveAgentSpared: the same task but the agent HAS a live
// stream — the agent may still be executing, so the sweeper must NOT touch
// it. This is the "not a pure 24h condition" guard: age alone is never
// sufficient.
func TestSweepStale_LiveAgentSpared(t *testing.T) {
	e, gdb := newSweepTestEngine(t)
	agentID := "agent-live"
	gdb.Create(&db.Agent{ID: agentID, ServerID: "srv-1", Status: "connected"})
	e.plane.Register(agentID, 8)

	old := time.Now().Add(-48 * time.Hour)
	insertTask(t, gdb, "task-slow", "running", nil, &old)

	e.sweepStale(context.Background())

	var task db.Task
	gdb.First(&task, "id = ?", "task-slow")
	if task.Status != "running" {
		t.Fatalf("status = %q, want running (live agent, task spared)", task.Status)
	}
}

// TestSweepStale_FreshTaskSpared: age below the cutoff is never touched
// (even offline — the agent may be mid-restart).
func TestSweepStale_FreshTaskSpared(t *testing.T) {
	e, gdb := newSweepTestEngine(t)
	recent := time.Now().Add(-23 * time.Hour)
	insertTask(t, gdb, "task-fresh", "running", nil, &recent)

	e.sweepStale(context.Background())

	var task db.Task
	gdb.First(&task, "id = ?", "task-fresh")
	if task.Status != "running" {
		t.Fatalf("status = %q, want running (below cutoff)", task.Status)
	}
}

// TestSweepStale_DeadlineTaskOwnsIt: a task WITH a deadline goes through
// step 3 (deadline_expired), not the stale path — step 4's WHERE excludes
// deadline rows.
func TestSweepStale_DeadlineTaskOwnsIt(t *testing.T) {
	e, gdb := newSweepTestEngine(t)
	dead := time.Now().Add(-25 * time.Hour)
	insertTask(t, gdb, "task-deadline", "running", &dead, &dead)

	e.sweep(context.Background())

	var task db.Task
	gdb.First(&task, "id = ?", "task-deadline")
	if task.Status != "expired" || task.ErrorCode != "deadline_expired" {
		t.Fatalf("want deadline_expired, got status=%q code=%q", task.Status, task.ErrorCode)
	}
}

// TestSweepStale_DispatchedZombieAlsoSwept: the dispatched state is swept
// too (agent acked the dispatch message but died before running).
func TestSweepStale_DispatchedZombieAlsoSwept(t *testing.T) {
	e, gdb := newSweepTestEngine(t)
	old := time.Now().Add(-30 * time.Hour)
	insertTask(t, gdb, "task-disp", "dispatched", nil, &old)

	e.sweepStale(context.Background())

	var task db.Task
	gdb.First(&task, "id = ?", "task-disp")
	if task.Status != "expired" || task.ErrorCode != "swept_stale" {
		t.Fatalf("want expired/swept_stale, got %q/%q", task.Status, task.ErrorCode)
	}
}

// --- docker op registration + duplicate submission (M2.1) ----------------------

// TestDockerOpsRegistered: the central op table mirrors the agent's seven
// docker ops with the right risk/privilege classes.
func TestDockerOpsRegistered(t *testing.T) {
	ops := CentralOpRegistry()
	want := map[string]string{
		"docker.info":              "read",
		"docker.container.list":    "read",
		"docker.container.inspect": "read",
		"docker.container.stats":   "read",
		"docker.container.start":   "write",
		"docker.container.stop":    "write",
		"docker.container.restart": "write",
	}
	for name, risk := range want {
		spec, ok := ops[name]
		if !ok {
			t.Fatalf("%s missing from central registry", name)
		}
		if spec.Risk != risk || spec.Privilege != "root" {
			t.Errorf("%s: risk=%s privilege=%s, want %s/root", name, spec.Risk, spec.Privilege, risk)
		}
	}
}

// TestCreateTask_DockerDuplicateSubmission: the same idempotency key
// submitted twice creates ONE task (the second call replays). This is the
// task-layer half of the owner's duplicate-submission requirement; the REST
// wrapper delegates here.
func TestCreateTask_DockerDuplicateSubmission(t *testing.T) {
	e, gdb := newSweepTestEngine(t)
	params := []byte(`{"target":"web"}`)
	first, replayed, err := e.CreateTask(context.Background(), CreateRequest{
		ScopeServerID: "srv-1", Op: "docker.container.start",
		ParamsJSON: params, IdempotencyKey: "docker-idem-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if replayed || first.Op != "docker.container.start" || first.RunAs != "root" {
		t.Fatalf("first: replayed=%v op=%s run_as=%s", replayed, first.Op, first.RunAs)
	}
	second, replayed2, err := e.CreateTask(context.Background(), CreateRequest{
		ScopeServerID: "srv-1", Op: "docker.container.start",
		ParamsJSON: params, IdempotencyKey: "docker-idem-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !replayed2 || second.ID != first.ID {
		t.Fatalf("second: replayed=%v id=%s (first %s)", replayed2, second.ID, first.ID)
	}
	var cnt int64
	gdb.Model(&db.Task{}).Where("op = ?", "docker.container.start").Count(&cnt)
	if cnt != 1 {
		t.Fatalf("task rows = %d, want 1", cnt)
	}
}

// TestCreateTask_DockerBadParams: protojson validation rejects garbage
// params before any task row exists.
func TestCreateTask_DockerBadParams(t *testing.T) {
	e, gdb := newSweepTestEngine(t)
	_, _, err := e.CreateTask(context.Background(), CreateRequest{
		ScopeServerID: "srv-1", Op: "docker.container.stop",
		ParamsJSON: []byte(`{"timeout":"not-a-number"}`),
	})
	if err == nil {
		t.Fatal("bad params must fail")
	}
	var cnt int64
	gdb.Model(&db.Task{}).Count(&cnt)
	if cnt != 0 {
		t.Fatalf("task rows = %d, want 0", cnt)
	}
}
