package rootd

import (
	"sync"
)

// Admission is the rootd in-process admission gate (ADR-0011 §原子准入).
//
// Capacity accounting is reserve-based: at admission an op reserves
// estimate_bytes (op-declared cap, default 4KB); the release callback runs
// when the write completes or fails. The threshold is judged on
// reserved + written (trail usage), never on current disk occupancy, and is
// not bypassable: every destructive op passes through TryAcquire before its
// Intent is persisted, so admission failure rejects the op BEFORE execution.
type Admission struct {
	mu       sync.Mutex
	reserved int64        // sum of in-flight estimates
	quota    int64        // normal audit budget in bytes (ADR: 512MB)
	warnPct  int64        // 75
	hardPct  int64        // 90 — admission refuses at/above this
	usage    func() int64 // current trail usage (bytes)
}

// Default admission thresholds (ADR-0011 §容量保护).
const (
	DefaultAdmissionQuota = 512 * 1024 * 1024 // 512MB normal audit budget
	DefaultOpEstimate     = 4 * 1024          // 4KB per destructive op
)

// NewAdmission builds the gate. usage must report the current audit trail
// usage in bytes (sum of generation files); it is sampled at acquire time.
func NewAdmission(quota int64, usage func() int64) *Admission {
	if quota <= 0 {
		quota = DefaultAdmissionQuota
	}
	return &Admission{
		quota:   quota,
		warnPct: 75,
		hardPct: 90,
		usage:   usage,
	}
}

// TryAcquire reserves estimate bytes. ok=false means the gate is closed
// (reserved + usage ≥ 90% of quota) or the intent cannot be guaranteed —
// the caller must reject the op BEFORE execution (audit-capacity-exhausted).
// release decrements the reservation; it is idempotent-safe for the happy
// path (call exactly once).
func (a *Admission) TryAcquire(estimate int64) (release func(), ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var used int64
	if a.usage != nil {
		used = a.usage()
	}
	limit := a.quota * a.hardPct / 100
	if a.reserved+used+estimate > limit {
		return nil, false
	}
	a.reserved += estimate
	var once sync.Once
	return func() {
		once.Do(func() {
			a.mu.Lock()
			a.reserved -= estimate
			a.mu.Unlock()
		})
	}, true
}

// Reserved reports the in-flight reservation sum.
func (a *Admission) Reserved() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.reserved
}

// Tier classifies current usage against the quota (75/90/100 markers).
func (a *Admission) Tier() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	var used int64
	if a.usage != nil {
		used = a.usage()
	}
	return used * 100 / a.quota
}
