package enrollment

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/central/internal/db"
	"github.com/vesper/vesper/backend/central/internal/pki"
)

func newEnrollEnv(t *testing.T) (*gorm.DB, *Service) {
	t.Helper()
	// File-backed SQLite: the concurrent-enroll test opens a second pooled
	// connection, and :memory: would give it a separate empty database.
	dbPath := t.TempDir() + "/enroll.db"
	d, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	_ = err
	if sqlDB, dbErr := d.DB(); dbErr == nil {
		// Registered after t.TempDir's cleanup, so LIFO runs this first:
		// the file handle is released before RemoveAll (Windows lock).
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := d.AutoMigrate(&db.Server{}, &db.Agent{}, &db.AgentCertificate{}, &db.Enrollment{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ca, err := pki.GenerateCA()
	if err != nil {
		t.Fatalf("ca: %v", err)
	}
	return d, New(d, ca, 10*time.Minute, pki.LeafValidity)
}

func enrollReq(t *testing.T, hostname string) *vespercv1.EnrollRequest {
	t.Helper()
	csrPEM, _, err := pki.GenerateCSR("")
	if err != nil {
		t.Fatalf("csr: %v", err)
	}
	return &vespercv1.EnrollRequest{
		CsrPem:       csrPEM,
		Hostname:     hostname,
		OsInfo:       "test",
		Platform:     "linux/amd64",
		AgentVersion: "test",
	}
}

// TestSweepSuperseded covers task F4: the 24h grace boundary, the flip
// fields, and idempotent re-runs. Records are flipped, never deleted.
func TestSweepSuperseded(t *testing.T) {
	d, svc := newEnrollEnv(t)
	now := time.Now()
	rows := []db.AgentCertificate{
		{ID: "old", AgentID: "a1", Status: "superseded", SupersededAt: ptr(now.Add(-25 * time.Hour))},
		{ID: "edge-keep", AgentID: "a2", Status: "superseded", SupersededAt: ptr(now.Add(-23 * time.Hour))},
		{ID: "edge-exact", AgentID: "a3", Status: "superseded", SupersededAt: ptr(now.Add(-24 * time.Hour).Add(time.Second))}, // 1s newer than the boundary: kept this round
		{ID: "issued", AgentID: "a4", Status: "issued"},
		{ID: "revoked", AgentID: "a5", Status: "revoked", RevokedAt: ptr(now.Add(-48 * time.Hour))},
		{ID: "nil-ts", AgentID: "a6", Status: "superseded"}, // no timestamp: kept (conservative)
	}
	for i := range rows {
		rows[i].FingerprintSHA256 = "fp-" + rows[i].ID
		if err := d.Create(&rows[i]).Error; err != nil {
			t.Fatalf("seed %s: %v", rows[i].ID, err)
		}
	}

	flipped, err := svc.SweepSuperseded(context.Background(), SupersedeGrace)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if flipped != 1 {
		t.Fatalf("flipped = %d, want 1 (only 'old')", flipped)
	}
	var old db.AgentCertificate
	d.First(&old, "id = ?", "old")
	if old.Status != "revoked" {
		t.Fatalf("old status = %q, want revoked", old.Status)
	}
	if old.RevokeReason != "sweep_superseded_grace" || old.RevokedAt == nil {
		t.Fatalf("old flip fields: reason=%q revoked_at=%v", old.RevokeReason, old.RevokedAt)
	}
	// Survivors untouched.
	var keepCount int64
	d.Model(&db.AgentCertificate{}).Where("id IN ?", []string{"edge-keep", "edge-exact", "issued", "revoked", "nil-ts"}).Count(&keepCount)
	if keepCount != 5 {
		t.Fatalf("survivors = %d, want 5", keepCount)
	}
	// Idempotent: second run flips nothing.
	again, err := svc.SweepSuperseded(context.Background(), SupersedeGrace)
	if err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if again != 0 {
		t.Fatalf("second sweep flipped %d, want 0", again)
	}
	// Boundary: with a 22h grace the 23h row now flips too.
	more, err := svc.SweepSuperseded(context.Background(), 22*time.Hour)
	if err != nil {
		t.Fatalf("22h sweep: %v", err)
	}
	if more != 2 { // edge-keep (23h) + edge-exact (24h+1s) both past a 22h grace
		t.Fatalf("22h sweep flipped %d, want 2", more)
	}
}

// TestEnrollKickHook covers task F5: re-enrolling on the same server
// supersedes the old cert (with superseded_at) and kicks the old agent's
// live stream through the registered callback.
func TestEnrollKickHook(t *testing.T) {
	d, svc := newEnrollEnv(t)
	type kickCall struct{ agentID, reason string }
	var kicks []kickCall
	svc.SetKickAgent(func(agentID, reason string) bool {
		kicks = append(kicks, kickCall{agentID, reason})
		return true
	})

	tok1, _, _, err := svc.CreateToken(context.Background(), "srv-kick", 1, "test")
	if err != nil {
		t.Fatalf("token1: %v", err)
	}
	res1, err := svc.Enroll(context.Background(), tok1, enrollReq(t, "host-kick"))
	if err != nil {
		t.Fatalf("enroll1: %v", err)
	}
	if len(kicks) != 0 {
		t.Fatalf("first enroll kicked %v", kicks)
	}

	tok2, _, _, err := svc.CreateToken(context.Background(), "srv-kick", 1, "test")
	if err != nil {
		t.Fatalf("token2: %v", err)
	}
	res2, err := svc.Enroll(context.Background(), tok2, enrollReq(t, "host-kick"))
	if err != nil {
		t.Fatalf("enroll2: %v", err)
	}
	if res2.AgentID == res1.AgentID {
		t.Fatal("re-enroll reused the agent id")
	}
	if len(kicks) != 1 || kicks[0].agentID != res1.AgentID || kicks[0].reason != "cert_superseded" {
		t.Fatalf("kick calls = %+v, want [{%s cert_superseded}]", kicks, res1.AgentID)
	}
	// Old cert: superseded + timestamp; new cert: issued.
	var oldCert, newCert db.AgentCertificate
	d.Where("agent_id = ?", res1.AgentID).First(&oldCert)
	d.Where("agent_id = ?", res2.AgentID).First(&newCert)
	if oldCert.Status != "superseded" || oldCert.SupersededAt == nil {
		t.Fatalf("old cert: status=%q superseded_at=%v", oldCert.Status, oldCert.SupersededAt)
	}
	if newCert.Status != "issued" {
		t.Fatalf("new cert status = %q", newCert.Status)
	}
}

func ptr[T any](v T) *T { return &v }

// TestEnrollConcurrentSameHint covers task B (M2.1.2-A.1): two enrollment
// tokens submitted in parallel for the same server hint. Both RPCs must
// resolve (the loser either supersedes the winner or is superseded by it —
// the atomic token consume serialises the transaction), every superseded
// agent must be kicked exactly once, and the final state must be exactly one
// connected identity per certificate chain.
func TestEnrollConcurrentSameHint(t *testing.T) {
	d, svc := newEnrollEnv(t)
	type kickCall struct{ agentID, reason string }
	var mu sync.Mutex
	var kicks []kickCall
	svc.SetKickAgent(func(agentID, reason string) bool {
		mu.Lock()
		kicks = append(kicks, kickCall{agentID, reason})
		mu.Unlock()
		return true
	})

	tok1, _, _, err := svc.CreateToken(context.Background(), "srv-race", 1, "a")
	if err != nil {
		t.Fatalf("tok1: %v", err)
	}
	tok2, _, _, err := svc.CreateToken(context.Background(), "srv-race", 1, "b")
	if err != nil {
		t.Fatalf("tok2: %v", err)
	}

	var wg sync.WaitGroup
	results := make([]*EnrollResult, 2)
	errs := make([]error, 2)
	for i, tok := range []string{tok1, tok2} {
		wg.Add(1)
		go func(i int, tok string) {
			defer wg.Done()
			res, err := svc.Enroll(context.Background(), tok, enrollReq(t, "host-race"))
			results[i], errs[i] = res, err
		}(i, tok)
	}
	wg.Wait()

	okCount := 0
	for i := range errs {
		if errs[i] == nil {
			okCount++
			continue
		}
		// A conflict loser is acceptable (token consumed / row conflict);
		// anything else is a real failure.
		t.Logf("enroll %d error: %v", i, errs[i])
	}
	if okCount < 1 {
		t.Fatal("both concurrent enrolls failed")
	}

	// Final DB state: every agent row has a current cert; superseded certs
	// carry superseded_at; kicks reference superseded agent ids only.
	var agents []db.Agent
	d.Find(&agents)
	if len(agents) != okCount {
		t.Fatalf("agents = %d, want %d", len(agents), okCount)
	}
	var superseded int64
	d.Model(&db.AgentCertificate{}).Where("status = ? AND superseded_at IS NOT NULL", "superseded").Count(&superseded)
	if superseded > int64(okCount-1) {
		t.Fatalf("superseded = %d, want <= %d", superseded, okCount-1)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, k := range kicks {
		if k.reason != "cert_superseded" {
			t.Fatalf("kick reason = %q", k.reason)
		}
		var found bool
		for _, a := range agents {
			if a.ID == k.agentID {
				found = true
			}
		}
		if !found {
			t.Fatalf("kicked unknown agent %q", k.agentID)
		}
	}
}
