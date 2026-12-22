package rootd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

func TestAdmission_BelowThreshold(t *testing.T) {
	var usage int64
	a := NewAdmission(1000, func() int64 { return atomic.LoadInt64(&usage) })
	release, ok := a.TryAcquire(100)
	if !ok {
		t.Fatal("acquire refused below threshold")
	}
	if a.Reserved() != 100 {
		t.Errorf("reserved = %d, want 100", a.Reserved())
	}
	release()
	release() // idempotent
	if a.Reserved() != 0 {
		t.Errorf("reserved after release = %d, want 0", a.Reserved())
	}
}

func TestAdmission_ThresholdNotBypassable(t *testing.T) {
	// usage 850 + reserved 50 + estimate 100 = 1000 > 900 (90% of 1000).
	var usage int64 = 850
	atomic.StoreInt64(&usage, 850)
	a := NewAdmission(1000, func() int64 { return usage })
	release, ok := a.TryAcquire(50)
	if !ok {
		t.Fatal("first acquire refused")
	}
	if _, ok := a.TryAcquire(100); ok {
		t.Error("second acquire should be refused at 90%")
	}
	if _, ok := a.TryAcquire(49); ok {
		t.Error("850+50+49=949 > 900 should be refused")
	}
	release()
	// 850 + 0 + 49 = 899 ≤ 900 → admitted.
	if _, ok := a.TryAcquire(49); !ok {
		t.Error("after release, 899 ≤ 900 should be admitted")
	}
}

func TestAdmission_ConcurrentAccounting(t *testing.T) {
	// quota 1000, threshold 900, usage 0 → at most 9 concurrent 100-byte
	// reservations fit; every acquire must be accounted.
	a := NewAdmission(1000, func() int64 { return 0 })
	var admitted int64
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, ok := a.TryAcquire(100)
			if ok {
				atomic.AddInt64(&admitted, 1)
				release()
			}
		}()
	}
	wg.Wait()
	if a.Reserved() != 0 {
		t.Errorf("reserved after all released = %d, want 0", a.Reserved())
	}
	// Sequentially, all 50 fit (each releases before the next needs room).
	if admitted != 50 {
		t.Errorf("admitted = %d, want 50 (each releases immediately)", admitted)
	}
}

func TestAdmission_Tier(t *testing.T) {
	usage := int64(0)
	atomic.StoreInt64(&usage, 400)
	a := NewAdmission(512, func() int64 { return usage })
	if got := a.Tier(); got != 78 {
		t.Errorf("tier = %d, want 78 (400/512)", got)
	}
}

func TestServer_CapacityRefusesBeforeExecution(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()

	reg := NewRootRegistry()
	var executed int64
	reg.Register(&RootSpec{
		Name:   "test.destructive",
		Params: &vespercv1.CanaryWhoamiRequest{}, Result: &vespercv1.CanaryWhoamiResponse{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, peerUID string) (proto.Message, error) {
			atomic.AddInt64(&executed, 1)
			return &vespercv1.CanaryWhoamiResponse{}, nil
		},
	})

	srv := NewServer(reg, aw, nil)
	// usage 900 of 1000 → 90% gate closed even with zero reservation.
	usage := int64(900)
	srv.SetAdmission(NewAdmission(1000, func() int64 { return usage }))

	resp, err := srv.Invoke(context.Background(), &vespercv1.PrivilegedRequest{Op: "test.destructive"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Ok {
		t.Error("op should be refused at 90% usage")
	}
	if resp.ErrorCode != "audit_capacity" {
		t.Errorf("error code = %q, want audit_capacity", resp.ErrorCode)
	}
	if atomic.LoadInt64(&executed) != 0 {
		t.Error("handler executed despite admission failure")
	}
}

func TestServer_TruncateOldest(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()

	// Plant older generations.
	os.WriteFile(filepath.Join(dir, "rootd-audit-1.jsonl"), []byte("{}\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "rootd-audit-2.jsonl"), []byte("{}\n"), 0o640)
	// Bump current gen to 3 and reopen the trail there (windows: a gen-1
	// file with an open handle cannot be deleted).
	aw.mu.Lock()
	aw.gen = 3
	aw.file.Close()
	aw.openCurrent()
	aw.mu.Unlock()

	reg := NewRootRegistry()
	if err := RegisterCanary(reg); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(reg, aw, nil)
	r, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	srv.SetReserve(r)

	if !srv.truncateOldestLocked() {
		t.Fatal("truncateOldestLocked returned false")
	}
	if _, err := os.Stat(filepath.Join(dir, "rootd-audit-1.jsonl")); !os.IsNotExist(err) {
		t.Error("oldest gen not removed")
	}
	if srv.truncatedGens != 1 {
		t.Errorf("truncatedGens = %d, want 1", srv.truncatedGens)
	}
	// Intent + result pair on the reserve, no silent deletion.
	b, err := os.ReadFile(filepath.Join(dir, ".reserve", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"kind":"intent"`) || !strings.Contains(string(b), `"kind":"result"`) {
		t.Error("reserve missing intent/result pair")
	}
}
