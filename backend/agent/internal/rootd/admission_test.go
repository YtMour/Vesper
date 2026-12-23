package rootd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	// Ordering: the truncation intent is fsynced BEFORE the oldest generation
	// is deleted, the result lands after (no silent deletion, ADR-0011).
	ii := strings.Index(string(b), `"kind":"intent"`)
	ri := strings.Index(string(b), `"kind":"result"`)
	if ii < 0 || ri < 0 || ii > ri {
		t.Errorf("intent/result order: intent@%d result@%d", ii, ri)
	}
}

// --- F2: capacity tiers 75/90/100 (dedicated test dirs) ---------------------

// TestAdmission_TierBoundaries pins the 90% hard gate at its exact boundary:
// reserved+usage+estimate == limit admits, limit+1 refuses. The 75% tier is
// warning-only (admission stays open); 100% is the truncation last resort.
func TestAdmission_TierBoundaries(t *testing.T) {
	usage := int64(0)
	a := NewAdmission(1000, func() int64 { return usage })

	// 75% tier: warning only, gate open.
	usage = 750
	if got := a.Tier(); got != 75 {
		t.Errorf("tier at 750/1000 = %d, want 75", got)
	}
	rel, ok := a.TryAcquire(100) // 750+100=850 ≤ 900
	if !ok {
		t.Fatal("75% tier should admit")
	}
	rel()

	// Exact 90% boundary: 800+100 == 900 admits (not >).
	usage = 800
	rel, ok = a.TryAcquire(100)
	if !ok {
		t.Fatal("900 == limit should admit (gate is strictly greater)")
	}
	rel()

	// One byte over: 801+100 == 901 > 900 refuses.
	usage = 801
	if _, ok := a.TryAcquire(100); ok {
		t.Error("901 > 900 must refuse — 90% gate bypassable")
	}

	// 100%: truncation territory; gate closed even for tiny estimates.
	usage = 1000
	if got := a.Tier(); got != 100 {
		t.Errorf("tier at 1000/1000 = %d, want 100", got)
	}
	if _, ok := a.TryAcquire(1); ok {
		t.Error("100% usage must refuse (truncate path owns this case)")
	}
}

// --- F3: concurrent admission -------------------------------------------------

// TestAdmission_ReleaseIdempotent: double release decrements once (sync.Once)
// and the freed reservation is re-admittable.
func TestAdmission_ReleaseIdempotent(t *testing.T) {
	a := NewAdmission(1000, func() int64 { return 0 })
	rel, ok := a.TryAcquire(400)
	if !ok {
		t.Fatal("first acquire failed")
	}
	rel()
	rel() // idempotent
	if a.Reserved() != 0 {
		t.Errorf("reserved = %d after double release, want 0", a.Reserved())
	}
	rel2, ok := a.TryAcquire(400)
	if !ok {
		t.Fatal("re-admission after release failed")
	}
	if a.Reserved() != 400 {
		t.Errorf("reserved = %d after re-admission, want 400", a.Reserved())
	}
	rel2()
}

// TestAdmission_ConcurrentNotBypassable fires 200 racing TryAcquire calls at
// a gate that fits exactly 9 estimates (quota 1000, limit 900, estimate 100):
// exactly 9 may win, the check+reserve is atomic, and releasing all 9 frees
// the gate for a second round.
func TestAdmission_ConcurrentNotBypassable(t *testing.T) {
	const (
		n        = 200
		estimate = 100
		wantWin  = 9 // 9*100 = 900 ≤ limit; 10th would be 1000 > 900
	)
	a := NewAdmission(1000, func() int64 { return 0 })

	releases := make(chan func(), n)
	var mu sync.Mutex
	var wins int64

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rel, ok := a.TryAcquire(estimate)
			if ok {
				mu.Lock()
				wins++
				mu.Unlock()
				releases <- rel
			}
		}()
	}
	close(start)
	wg.Wait()

	if wins != wantWin {
		t.Fatalf("winners = %d, want %d (90%% gate bypassable?)", wins, wantWin)
	}
	if a.Reserved() != int64(wantWin*estimate) {
		t.Errorf("reserved = %d, want %d", a.Reserved(), wantWin*estimate)
	}

	// Drain all reservations, then re-admit the full set.
	for i := 0; i < wantWin; i++ {
		(<-releases)()
	}
	if a.Reserved() != 0 {
		t.Fatalf("reserved = %d after full release, want 0", a.Reserved())
	}
	readmitted := 0
	for i := 0; i < wantWin; i++ {
		rel, ok := a.TryAcquire(estimate)
		if !ok {
			break
		}
		readmitted++
		_ = rel
	}
	if readmitted != wantWin {
		t.Errorf("re-admitted = %d, want %d", readmitted, wantWin)
	}
}

// TestServer_DestructiveConcurrentIntentBeforeExecution fires 50 concurrent
// destructive invokes at a gate that fits exactly 2 (quota 10000, limit 9000,
// estimate 4096). Checkpoint: op A parks inside the handler holding s.mu, op
// B has reserved (8192) but is parked on s.mu BEFORE its intent, and the 48
// refused attempts are queued on s.mu (their truncate-retry cannot run) — so
// executed==1, refused==0, exactly one persisted intent. After release the
// queued refuses drain (each re-checks admission via the truncate-retry, so
// cascading admits are legitimate once capacity frees); the invariant is
// intents == executions and reserved drains to zero.
func TestServer_DestructiveConcurrentIntentBeforeExecution(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()

	const (
		n         = 50
		wantAdmit = 2 // 2*4096 = 8192 <= 9000; a 3rd would make 12288 > 9000
	)
	entered := make(chan struct{}, n)
	release := make(chan struct{})
	var executed atomic.Int64

	reg := NewRootRegistry()
	reg.Register(&RootSpec{
		Name:   "test.destructive",
		Params: &vespercv1.CanaryWhoamiRequest{}, Result: &vespercv1.CanaryWhoamiResponse{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, peerUID string) (proto.Message, error) {
			executed.Add(1)
			entered <- struct{}{}
			<-release
			return &vespercv1.CanaryWhoamiResponse{}, nil
		},
	})

	srv := NewServer(reg, aw, nil)
	adm := NewAdmission(10000, func() int64 { return 0 })
	srv.SetAdmission(adm)

	var refused atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := srv.Invoke(context.Background(), &vespercv1.PrivilegedRequest{Op: "test.destructive"})
			if err != nil {
				t.Error(err)
				return
			}
			if !resp.Ok {
				refused.Add(1)
			}
		}()
	}

	// Checkpoint: both reservations held (8192), first handler parked.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && adm.Reserved() != int64(wantAdmit)*DefaultOpEstimate {
		time.Sleep(2 * time.Millisecond)
	}
	if adm.Reserved() != int64(wantAdmit)*DefaultOpEstimate {
		t.Fatalf("reserved = %d at checkpoint, want %d", adm.Reserved(), wantAdmit*DefaultOpEstimate)
	}
	<-entered // A parked in the handler
	// Give the refuse attempts time to queue on s.mu (they cannot return
	// while A holds it, so this window is deterministic, not a race).
	time.Sleep(150 * time.Millisecond)

	if got := executed.Load(); got != 1 {
		t.Fatalf("executed = %d at checkpoint, want 1 (B must wait for s.mu, not race ahead)", got)
	}
	if got := refused.Load(); got != 0 {
		t.Fatalf("refused = %d at checkpoint, want 0 (refuse attempts must queue on s.mu)", got)
	}
	if got := countAuditLines(dir, `"kind":"intent"`); got != 1 {
		t.Fatalf("intents = %d at checkpoint, want 1 (B's intent must not be persisted before its lock)", got)
	}

	// Release: A completes, B runs, queued refuses drain.
	close(release)
	wg.Wait()

	if got := executed.Load(); got < wantAdmit {
		t.Errorf("executed = %d, want >= %d", got, wantAdmit)
	}
	if e, r := executed.Load(), refused.Load(); e+r != n {
		t.Errorf("executed(%d) + refused(%d) = %d, want %d", e, r, e+r, n)
	}
	if got := adm.Reserved(); got != 0 {
		t.Errorf("reserved after drain = %d, want 0", got)
	}
	// Every execution carries exactly one persisted intent — the two-phase
	// audit holds under concurrency.
	if got := countAuditLines(dir, `"kind":"intent"`); got != int(executed.Load()) {
		t.Errorf("audit intents = %d, want %d (intent/execution mismatch)", got, executed.Load())
	}
}

// TestServer_DestructiveSerializesUnderLock pins the P1 lock-key semantics:
// the intent path holds s.mu across execution, so two concurrent destructive
// ops BOTH reserve (the 90% gate counts reservations of blocked intents) but
// only ONE executes at a time — the second enters its intent+handler only
// after the first completes.
func TestServer_DestructiveSerializesUnderLock(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()

	const wantAdmit = 2 // quota 10000, limit 9000, estimate 4096
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var executed atomic.Int64

	reg := NewRootRegistry()
	reg.Register(&RootSpec{
		Name:   "test.destructive",
		Params: &vespercv1.CanaryWhoamiRequest{}, Result: &vespercv1.CanaryWhoamiResponse{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, peerUID string) (proto.Message, error) {
			executed.Add(1)
			entered <- struct{}{}
			<-release
			return &vespercv1.CanaryWhoamiResponse{}, nil
		},
	})

	srv := NewServer(reg, aw, nil)
	adm := NewAdmission(10000, func() int64 { return 0 })
	srv.SetAdmission(adm)

	var wg sync.WaitGroup
	for i := 0; i < wantAdmit; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := srv.Invoke(context.Background(), &vespercv1.PrivilegedRequest{Op: "test.destructive"})
			if err != nil || !resp.Ok {
				t.Errorf("invoke: err=%v ok=%v", err, resp != nil && resp.Ok)
			}
		}()
	}

	// Both reserve (8192) even though only one can execute: the second is
	// parked on s.mu, not on the admission gate.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && adm.Reserved() != int64(wantAdmit)*DefaultOpEstimate {
		time.Sleep(2 * time.Millisecond)
	}
	if adm.Reserved() != int64(wantAdmit)*DefaultOpEstimate {
		t.Fatalf("reserved = %d, want %d", adm.Reserved(), wantAdmit*DefaultOpEstimate)
	}

	// First handler parks; the second must NOT have executed yet.
	<-entered
	if got := executed.Load(); got != 1 {
		t.Fatalf("executed = %d while first handler is parked, want 1 (lock not serializing?)", got)
	}

	close(release) // first completes; second runs its intent+handler and parks
	<-entered
	if got := executed.Load(); got != 2 {
		t.Errorf("executed = %d after release, want 2", got)
	}
	wg.Wait()
	if got := adm.Reserved(); got != 0 {
		t.Errorf("reserved after drain = %d, want 0", got)
	}
}

// TestServer_IntentWriteFailureReleasesReservation breaks the audit trail
// (closed generation file) so the destructive intent AppendSync fails: the
// op must be refused with audit_capacity, the handler must NOT execute, and
// the reservation must be released.
func TestServer_IntentWriteFailureReleasesReservation(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()

	reg := NewRootRegistry()
	var executed atomic.Int64
	reg.Register(&RootSpec{
		Name:   "test.destructive",
		Params: &vespercv1.CanaryWhoamiRequest{}, Result: &vespercv1.CanaryWhoamiResponse{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, peerUID string) (proto.Message, error) {
			executed.Add(1)
			return &vespercv1.CanaryWhoamiResponse{}, nil
		},
	})

	srv := NewServer(reg, aw, nil)
	adm := NewAdmission(10000, func() int64 { return 0 })
	srv.SetAdmission(adm)

	// Break the trail: close the underlying generation file so AppendSync
	// fails on a closed fd.
	aw.mu.Lock()
	_ = aw.file.Close()
	aw.mu.Unlock()

	resp, err := srv.Invoke(context.Background(), &vespercv1.PrivilegedRequest{Op: "test.destructive"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Ok {
		t.Error("op should be refused when the intent write fails")
	}
	if resp.ErrorCode != "audit_capacity" {
		t.Errorf("error code = %q, want audit_capacity", resp.ErrorCode)
	}
	if executed.Load() != 0 {
		t.Error("handler executed despite intent failure")
	}
	if adm.Reserved() != 0 {
		t.Errorf("reserved = %d after intent failure, want 0 (released)", adm.Reserved())
	}
}

// countAuditLines counts lines containing needle across every audit
// generation file in dir.
func countAuditLines(dir, needle string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return -1
	}
	total := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "rootd-audit-") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, needle) {
				total++
			}
		}
	}
	return total
}

// --- marker #13: single-generation capacity last resort ---------------------

// TestServer_SingleGenCapacityRescue pins the marker #13 fix: with only one
// generation on disk (quota < rotation threshold), truncateOldestLocked has
// nothing strictly older to delete and the 100% last resort used to die —
// every destructive op refused forever. The fix rotates first (the current
// gen becomes an older generation, sealed + fsynced by the writer) and then
// truncates it. The rotated-out content is exactly what the 100% last resort
// is allowed to sacrifice; the truncation intent/result pair still audits the
// sacrifice, and the intent record lands BEFORE the delete (ADR-0011).
//
// The pre-fix behavior (red): refuse with audit_capacity, write_failures++,
// no rescue possible. Post-fix (green): the op executes.
func TestServer_SingleGenCapacityRescue(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()

	// Single generation only: gen 1 is the current trail file.
	aw.mu.Lock()
	genBefore := aw.gen
	aw.mu.Unlock()
	if genBefore != 1 {
		t.Fatalf("fixture: want single gen 1, got %d", genBefore)
	}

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
	r, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	srv.SetReserve(r)

	// Quota 100_000 with the real usage stub. Plant gen-1 at ~96KB (96% of
	// quota, above the 90% hard gate AND above the 4KB estimate so the
	// first TryAcquire fails) — quota must exceed the estimate or the gate
	// could never pass even at usage 0.
	os.WriteFile(filepath.Join(dir, "rootd-audit-1.jsonl"),
		[]byte(strings.Repeat("x", 96*1024)), 0o640)
	aw.mu.Lock()
	aw.path = filepath.Join(dir, "rootd-audit-1.jsonl")
	aw.size = 96 * 1024
	aw.mu.Unlock()
	srv.SetAdmission(NewAdmission(100_000, func() int64 { return aw.Usage() }))

	resp, err := srv.Invoke(context.Background(), &vespercv1.PrivilegedRequest{Op: "test.destructive"})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Ok {
		t.Fatalf("single-gen rescue: op should succeed after rotate+truncate, got error=%q code=%q",
			resp.Error, resp.ErrorCode)
	}
	if atomic.LoadInt64(&executed) != 1 {
		t.Error("handler did not execute after rescue")
	}
	if srv.truncatedGens != 1 {
		t.Errorf("truncatedGens = %d, want 1", srv.truncatedGens)
	}
	aw.mu.Lock()
	genAfter := aw.gen
	aw.mu.Unlock()
	if genAfter != 2 {
		t.Errorf("gen after rescue = %d, want 2 (rotate happened)", genAfter)
	}
	// The rotated-out gen-1 file was deleted.
	if _, err := os.Stat(filepath.Join(dir, "rootd-audit-1.jsonl")); !os.IsNotExist(err) {
		t.Error("rotated-out gen-1 file should be gone after truncate")
	}
	// Intent/result pair on the reserve audited the sacrifice.
	b, err := os.ReadFile(filepath.Join(dir, ".reserve", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"op_id":"trunc-1"`) {
		t.Errorf("reserve missing trunc-1 pair:\n%s", b)
	}
	// Ordering: truncation intent fsynced BEFORE the gen-1 delete.
	ii := strings.Index(string(b), `"kind":"intent"`)
	ri := strings.Index(string(b), `"kind":"result"`)
	if ii < 0 || ri < 0 || ii > ri {
		t.Errorf("intent/result order: intent@%d result@%d", ii, ri)
	}
}

// TestServer_SingleGenRescueKeepsLiveTrail pins the "must not destroy the
// last VALID audit data" guard: after the rescue, the CURRENT generation's
// trail file exists and the audit writer can still append to it. The
// sacrifice is the sealed rotated-out generation only.
func TestServer_SingleGenRescueKeepsLiveTrail(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, DefaultRotationBytes, DefaultReserveBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer aw.Close()

	reg := NewRootRegistry()
	reg.Register(&RootSpec{
		Name:   "test.destructive",
		Params: &vespercv1.CanaryWhoamiRequest{}, Result: &vespercv1.CanaryWhoamiResponse{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, peerUID string) (proto.Message, error) {
			return &vespercv1.CanaryWhoamiResponse{}, nil
		},
	})
	srv := NewServer(reg, aw, nil)
	r, err := NewReserveWriter(dir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	srv.SetReserve(r)
	os.WriteFile(filepath.Join(dir, "rootd-audit-1.jsonl"),
		[]byte(strings.Repeat("x", 96*1024)), 0o640)
	aw.mu.Lock()
	aw.path = filepath.Join(dir, "rootd-audit-1.jsonl")
	aw.size = 96 * 1024
	aw.mu.Unlock()
	srv.SetAdmission(NewAdmission(100_000, func() int64 { return aw.Usage() }))

	resp, err := srv.Invoke(context.Background(), &vespercv1.PrivilegedRequest{Op: "test.destructive"})
	if err != nil || !resp.Ok {
		t.Fatalf("rescue op: ok=%v err=%v code=%q", resp.GetOk(), err, resp.GetErrorCode())
	}

	// Live trail: gen-2 file exists on disk and the writer appends into it.
	live := filepath.Join(dir, fmt.Sprintf("rootd-audit-%d.jsonl", 2))
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("live gen-2 trail missing after rescue: %v", err)
	}
	rec, err := aw.Append(&vespercv1.RootdAuditRecord{Op: "test.after_rescue", Gen: 0, Seq: 0})
	if err != nil {
		t.Fatalf("append after rescue: %v", err)
	}
	if rec.Gen != 2 {
		t.Errorf("post-rescue record gen = %d, want 2", rec.Gen)
	}
	// CurrentPath() takes w.mu internally — read it before the manual lock.
	cur := aw.CurrentPath()
	aw.mu.Lock()
	size := aw.size
	aw.mu.Unlock()
	f, err := os.Stat(cur)
	if err != nil || size == 0 || f.Size() == 0 {
		t.Errorf("current trail empty/missing after append: path=%s size=%d stat=%v err=%v", cur, size, f.Size(), err)
	}
}
