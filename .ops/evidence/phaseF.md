# Phase F — Capacity live-fire (F1 reserve preallocation, F2/F2b gradient, F3 concurrency)

VPS 147.125.241.159, 2026-12-22 19:22–19:35 UTC. Second/third rootd instances on
dedicated dirs; main lane untouched. rootd binary: ef8bfb3 (standalone admission
quota knob).

## F1 — Physical reserve preallocation (f2ed8e9)

After rootd swap (main lane):

```
$ stat -c "%n | %U %G %a %A | size=%s" \
    /var/lib/vesper/rootd/audit/.reserve /var/lib/vesper/rootd/audit/.reserve/events.jsonl
/var/lib/vesper/rootd/audit/.reserve | root vesper-agent 700 drwx------ | size=4096
/var/lib/vesper/rootd/audit/.reserve/events.jsonl | root vesper-agent 600 -rw------- | size=1048576
```

- `.reserve/` **drwx------** (setgid cleared — b85b4dc fix holds under the new
  binary) ✓
- `events.jsonl` **size=1048576** (1MB physically preallocated, O_EXCL create +
  ftruncate) ✓ — zero-filled tail confirmed via od
- Re-checked after the ef8bfb3 swap: still 1048576
- Path note: lead's brief said `/var/lib/vesper/agent/rootd-audit/.reserve/…`;
  real installer path is `/var/lib/vesper/rootd/audit/.reserve/…` (g-phase.sh
  default fixed in 051bb52 for the same reason)

## F2 — Capacity gradient (quota 65536, second rootd)

Setup: `/opt/vesper-f2`, no whitelist, `VESPER_ROOTD_ADMISSION_QUOTA=65536`,
`VESPER_ROOTD_ALLOW_NONROOT=1`, nohup standalone binary.

### The quota-knob distinction (ef8bfb3)

```
$ stat -c "%s" /opt/vesper-f2/audit/.reserve/events.jsonl
1048576        ← NOT 65536
```

Two knobs, not one:

| Knob | Feeds | File/limit |
|---|---|---|
| `-reserve-bytes` (default 1MB) | ReserveWriter.ftruncate (reserve.go:92) | events.jsonl size — **1048576 here** |
| `-admission-quota` / `VESPER_ROOTD_ADMISSION_QUOTA` (ef8bfb3) | Admission gate 75/90/100 thresholds | reject line = quota×90% |

**Behavioral proof the quota was read**: every reserve event carries
`quota=65536` (e.g. `tier=79% usage=51933 quota=65536`), and the reject line
bites at 58982 = 65536×90% exactly.

### Gradient (path A: peerprobe mark flood, ~506 B/mark)

| Tier | Usage | Probe | Result |
|---|---|---|---|
| calib | 5057 B (7%) | 10 marks | all ok |
| ≥75% | 49441 (75%) | mark | **ok=true** lines=101; warnings `audit.capacity_warning tier=79-84%` |
| ≥90% (effective) | 55137 (84%) | mark | **`ok=false error_code=audit_capacity`** — 55137+4096=59233 > 58982 |
| 106% (garbage) | 70225 | mark | **audit_capacity** + `tier=100% usage=70225` event |

audit_state.json final: `usage_bytes=70225, write_failures=2, dropped_events=2,
truncated_gens_total=0, reserve_exhausted=false`. Mark file 111 lines (every
accepted mark appended; rejected probes appended nothing).

**Finding — truncate rescue needs multiple gens**: the whole fill sat in ONE gen
(default rotation), TruncateOldest had nothing to delete → straight reject.
`truncated_gens_total=0`, no `audit.truncated` events. (Path B garbage fill:
`truncate -s` sparse gen `rootd-audit-99.jsonl`, counted by fi.Size().)

## F2b — Rotation + truncate rescue (`-rotation-bytes 4096`)

### Run 1 companion proof (first f23-run, unbounded)

rootd.log:

```
msg="rootd audit truncated" gen=1 reason=capacity
msg="rootd invoke" op=canary.mark peer_uid=0:0 ok=true duration_ms=3 idem=f2b-rescue
```

Reject → truncate oldest gen → **retry succeeds** → mark appended. Rescue path
live. (Run 1 also exposed the rotation-retention saturation below.)

### Run 2 (bounded, clean evidence)

```
fill: 111 marks → usage 55012 (83.9%), 14 gens
warnings: tier=79-83% quota=65536 events
probe f2b-rescue: ok=true duration_ms=1
```

Boundary straddle documented: du-based usage 55012+4096=59108 > 58982, but
rootd's internal Usage() counts the **unflushed current gen from memory** —
internal ≈58696 < 58982 → admit. Run 1 (internal 59233 > limit) took the
truncate path. **Both sides of the admission line are now proven.**

### Rotation retention (operational finding)

Rotation **deletes old gens** (~14 × 4055 B ≈ 56.7 KB window): usage saturates
regardless of marks written. First F3 fill loop targeted 56000 — just above the
saturation max — and ran **32,908 marks** before I killed it. Fill targets must
sit below saturation; bounded loops (≤500) in the rerun.

## F3 — Concurrent admission (20 parallel canary.mark)

Setup: fresh `/opt/vesper-f3`, rotation 4096, bounded fill 110 marks (~84% zone,
14 gens), then 20 peerprobes in parallel (`&` + wait).

| Invariant | Expected | Actual |
|---|---|---|
| accepted + rejected == 20 | 20 | **17 + 3 = 20** ✓ |
| error codes | all audit_capacity | **3× audit_capacity** ✓ |
| mark delta == accepted | 17 | **127 − 110 = 17** ✓ |
| truncate rescue | reserved ≤ 90% after | **14 gens truncated**, usage 55KB→8158 B, `truncated_gens_total=14` ✓ |
| reserve events | audit.truncated pairs | **intent/result pairs, op_id trunc-12/13/14** ✓ |

audit_state: `gen=17, write_failures=3, dropped_events=3, truncated_gens_total=14`.
Sample latencies under contention: 14-46 ms (out-1/10/20 all ok=true,
bytesAppended 49-50).

Interpretation: each rejected probe triggered TruncateOldest → retry → admit;
3 probes lost the race (truncate couldn't free enough in time / gen count
exhausted mid-flood). Effective exactly-once held: 17 admits = 17 mark lines.

## F state after

- `/opt/vesper-f2` (gradient, 106% garbage), `/opt/vesper-f2b` (rescue, stopped),
  `/opt/vesper-f3` (concurrency) left in place for inspection
- F2 original rootd + F3 rootd still running (nohup, own sockets); main lane
  untouched — **kept for G-phase sampling reference** (G samples pidof
  vesper-rootd = first match = main; recorded)
- Main lane final: rootd active (ef8bfb3), mark file 61 lines, audit 378+ lines,
  reserve 1048576

## F deviations

1. Reserve size criterion (lead's "65536 == quota生效") conflated ReserveBytes
   with AdmissionQuota — behavioral proof via event `quota=65536` + 58982
   reject line instead.
2. F2 single-gen fill → no rescue (finding, not failure); F2b added rotation.
3. F3 first run: unbounded fill loop + saturation oscillation → 32908 marks,
   killed; bounded rerun.
4. Bare `wait` in the flood section waits for ALL background children incl. the
   nohup'd rootd → script hang; collected evidence manually from disk.
5. `pkill -f f23-run.sh` self-matched the exec session's own command line
   (regex `.` matches `2`, pattern text present in cmdline) → killed its own
   shell twice. Killed by pid thereafter.
6. Garbage gen files: `truncate -s` sparse files, counted by apparent size.

## F open issues

1. TruncateOldest can't rescue a single-gen dir (only current gen exists) —
   by design? A gen-rotation-on-pressure fallback would cover small-quota
   deployments.
2. Rotation retention window (~14 gens) silently caps usage — a monitor should
   alert on gens count, not just usage.
3. admission internal usage (memory, unflushed current gen) vs du-based external
   measurement differ by the unflushed tail — expected, documented.