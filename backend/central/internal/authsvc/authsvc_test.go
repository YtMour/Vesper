package authsvc

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/vesper/vesper/backend/central/internal/db"
)

// testDB is an in-memory-file SQLite (glebarez: pure-Go modernc dialect,
// named in TECH_STACK's agent-storage row) with the auth tables.
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	d, err := gorm.Open(sqlite.Open(t.TempDir()+"/auth.db"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	err = d.AutoMigrate(
		&db.User{}, &db.Role{}, &db.Permission{}, &db.UserRole{}, &db.RolePermission{},
		&db.ServerGrant{}, &db.Session{}, &db.APIKey{},
		&db.Server{}, &db.Agent{}, &db.Enrollment{}, &db.AgentCertificate{},
		&db.AuditLog{}, &db.MetricSample{}, &db.Task{},
	)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := d.DB(); err == nil {
			sqlDB.Close()
		}
	})
	return d
}

func TestArgonRoundTrip(t *testing.T) {
	encoded, err := HashPassword("hunter2-s3cret")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !VerifyPassword(encoded, "hunter2-s3cret") {
		t.Fatal("correct password rejected")
	}
	if VerifyPassword(encoded, "hunter3") {
		t.Fatal("wrong password accepted")
	}
	if VerifyPassword("garbage", "x") {
		t.Fatal("garbage hash accepted")
	}
	if VerifyPassword(encoded[:len(encoded)-2]+"xx", "hunter2-s3cret") {
		t.Fatal("corrupted hash accepted")
	}
}

func TestSeedBuiltinAndLogin(t *testing.T) {
	d := testDB(t)
	svc := New(d, time.Hour, false)
	if err := svc.SeedBuiltin("admin", "s3cret"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Idempotent re-seed.
	if err := svc.SeedBuiltin("admin", "s3cret"); err != nil {
		t.Fatalf("reseed: %v", err)
	}

	res, err := svc.Login(context.Background(), "admin", "s3cret", "1.2.3.4", "go-test")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if res.SessionID == "" || res.CSRFToken == "" || res.CookieValue == "" {
		t.Fatalf("empty session material: %+v", res)
	}
	found := false
	for _, p := range res.Perms {
		if p == PermServersUpdate {
			found = true
		}
	}
	if !found {
		t.Fatalf("owner perms missing servers:update: %v", res.Perms)
	}
	// Wrong password rejected.
	if _, err := svc.Login(context.Background(), "admin", "wrong", "1.2.3.4", "go-test"); err != ErrBadCredentials {
		t.Fatalf("wrong password: %v", err)
	}
	// Session lookup + logout.
	sess, err := svc.Session(context.Background(), res.CookieValue)
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	svc.Logout(context.Background(), sess.ID)
	if _, err := svc.Session(context.Background(), res.CookieValue); err == nil {
		t.Fatal("session survived logout")
	}
}

func TestLoginThrottle(t *testing.T) {
	d := testDB(t)
	svc := New(d, time.Hour, false)
	if err := svc.SeedBuiltin("admin", "s3cret"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	ctx := context.Background()
	for i := range 10 {
		if _, err := svc.Login(ctx, "admin", "wrong", "9.9.9.9", "go-test"); err != ErrBadCredentials {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := svc.Login(ctx, "admin", "s3cret", "9.9.9.9", "go-test"); err != ErrThrottled {
		t.Fatalf("11th attempt not throttled: %v", err)
	}
	svc.ResetThrottle()
	if _, err := svc.Login(ctx, "admin", "s3cret", "9.9.9.9", "go-test"); err != nil {
		t.Fatalf("after reset: %v", err)
	}
}
