# Phase D — Task audit closed loop (canary.mark full chain)

Executed 2026-12-22 ~19:00–19:02 UTC on top of phase C state. Dispatch driver:
`.ops/d_chain.py` (REST login admin + CSRF, POST /api/v1/tasks with
`scope_server_id=01a29f0f-261f…` (server vps-test-01), poll to terminal state).

## D0 — Two blockers found before the chain could run

1. **Central image stale**: running container was the phase-B build; taskengine
   rejected `canary.mark` (`400 taskengine: unknown op`). Lead's 1c731ea added the
   op to `backend/central/internal/taskengine/ops.go` *after* the image build.
   → Rebuilt `vesper-central:phase1` from repo HEAD (same tag, compose-pinned),
   save→gzip→upload→load→`compose up -d`. Bind-mount data survived (pki + pgdata).
   Post-rebuild task metadata: `risk=destructive, run_as=root` for canary.mark ✓.
2. **Agent op registry gap (fixed in code)**: with the new central, canary.mark
   dispatched → **agent rejected `op_not_found`**. rootd registers canary.mark
   (run.go) but `cmd/vesper-agent/main.go` serve-mode `opreg.Register` only had
   canary.whoami. → Patched (+4 lines), rebuilt agent ELF, redeployed:
   commit `ae8a7f5` fix(agent): register canary.mark in the serve-mode op registry.

Routing note: first dispatch attempts landed on **sim B** — taskengine resolves
`server_id + status=connected` with `Order("id DESC").First` (engine.go:209),
UUIDv7 ⇒ newest agent wins; sim B (enrolled 18:55) outranked the real agent.
`current_agent_id` (updated by every enroll) is never read by taskengine.
Killed sim B's serve → real agent became the dispatch target.

## D1/D2 — Destructive task end-to-end

REST dispatch: `op=canary.mark params={"note":"phaseD-e2e"} idempotency_key=phaseD3-e2e-1
correlation_id=phaseD-e2e scope_server_id=01a29f0f-261f…`

**Task 1 — central** (`01a29f21-616a-7b30-846c-c05b7eece4ab`):

```json
{"id": "01a29f21-616a-7b30-846c-c05b7eece4ab", "op": "canary.mark",
 "params": {"note": "phaseD-e2e"}, "status": "succeeded",
 "idempotency_key": "phaseD3-e2e-1", "correlation_id": "phaseD-e2e",
 "risk": "destructive", "run_as": "root",
 "dispatched_at": "2026-12-22T19:01:34.705249Z",
 "started_at": "2026-12-22T19:01:34.745403Z",
 "finished_at": "2026-12-22T19:01:34.748189Z",
 "result": {"path": "/var/lib/vesper/rootd/audit/canary-marks.jsonl",
            "lines": "3", "bytesAppended": "59"}}
```

**Task 2 — agent journal** (journal_seq advances 4→6, reconcile baseline was 4):

```
19:01:34.714 task accepted  task_id=01a29f21-616a… op=canary.mark journal_seq=5
19:01:34.720 task finished  task_id=01a29f21-616a… op=canary.mark state=succeeded journal_seq=6 duration_ms=5
```

**Task 3 — rootd audit** (intent-first, two-phase; seq 84→85):

```
seq=84 {"op":"canary.mark","peer_uid":"997:988","params_redacted":"\n\nphaseD-e2e",
        "result":"intent","kind":"intent","op_id":"01a29f21-617b-7cea-9789-69145fb8bca9"}
seq=85 {"op":"canary.mark","peer_uid":"997:988","params_redacted":"\n\nphaseD-e2e",
        "duration_ms":3,"result":"result","kind":"result","op_id":"01a29f21-617b-7cea-9789-69145fb8bca9"}
```

**Side effect — mark file** (written between intent ts …715 and result ts …719):

```
$ cat /var/lib/vesper/rootd/audit/canary-marks.jsonl
{"ts":1797965696,"note":"c2-probe","peer_uid":"0:0"}
{"ts":1797965716,"note":"c2-r2-probe","peer_uid":"0:0"}
{"ts":1797966094,"note":"phaseD-e2e","peer_uid":"997:988"}     ← D task
```

Chain verdict: dispatch → accept (journal 5) → authorize (SO_PEERCRED 997:988 in
whitelist) → **intent fsynced** (seq 84) → execute (mark line) → result (seq 85) →
central converged (succeeded, result carries mark path/lines/bytes). **PASS**

## D3 — correlation_id

- Central task row: `"correlation_id": "phaseD-e2e"` ✓
- Wire: `DispatchTask.CorrelationId` field exists (engine.go:225) ✓
- Agent journal log lines print task_id/op/journal_seq but **not** correlation_id
  (the journal DB row may carry it; the log line doesn't).
- rootd audit: **no task/correlation key at all** — `rootdclient.Invoke` sets
  `IdempotencyKey` on PrivilegedRequest but never `SessionId`, and RootdAuditRecord
  doesn't carry the idempotency key. The audit pair links via `op_id` (rootd-generated)
  + ts + params only.

**Gap for lead**: propagate task_id/correlation_id → `PrivilegedRequest.SessionId`
(field already exists and is audited on intent+result) so the three-way join is a
key equality instead of a ts/params correlation.

## D4 — Idempotency (no duplicate side effect)

Same `idempotency_key=phaseD3-e2e-1` re-POSTed:

```
create resp: id=01a29f21-616a… (SAME task) replayed=True status=succeeded
```

Mark file: **still 3 lines** (result.lines stayed "3"). Effective exactly-once ✓.

## D5 — Central audit query

```
$ curl -s -b cookie "http://127.0.0.1:8080/api/v1/audit"   → 100 items (page)
{"id": "01a29f16-8cf2…", "actor_type": "agent",
 "actor_id": "01a29f0f-261d-7b2c-be11-3d232f01d48e",
 "source": "agent_rootd", "server_id": "01a29f0f-261f…", …}
```

Rootd trail (tailer-forwarded RootdAuditBatch) lands in audit_logs with
`source=agent_rootd` + actor=agent ✓. Page returned the oldest 100 (18:48–18:49
window); no pagination/filter params exercised — note for follow-up.

## D6 — Read-op contrast (single-phase audit)

| Task | Op | Result | rootd audit shape |
|---|---|---|---|
| `01a29f21-6581` | canary.whoami | succeeded, `peerUid "997:988"`, ops `[canary.mark, canary.whoami]` | **one** record seq=86, no intent pair |
| `01a29f21-697d` | sys.info | succeeded, `run_as=agent`, full sysinfo result | **zero** rootd records (agent-level op) |

Read ops ride the single-result audit path; destructive ops get the intent/result
pair — exactly the ADR-0011 §121 discipline. **PASS**

## Phase D state after acceptance

- Real agent: connected, binaries = phase C + ae8a7f5.
- rootd: whitelist `0:0,997:988`, audit seq ~88+, mark file 3 lines + backup.
- Central: phase-C image (1c731ea source), agents: real connected, A disconnected
  (revoked), B disconnected (killed).
- `current_agent_id` was manually UPDATEd back to the real agent during D0
  (turned out irrelevant to routing — taskengine ignores it).

## Open issues (phase D)

1. **SessionId/correlation not propagated to rootd audit** (D3 gap) — one-line
   client change + record field already present.
2. **Task routing = newest connected agent per server** (`Order("id DESC")`) —
   with multiple agent rows (re-enroll supersede leaves old rows) dispatch can
   target a stale agent; current_agent_id unused. Consider routing via
   current_agent_id or server.current stream.
3. **Re-enroll supersede leaves old agent rows** connected/streaming (phase C
   finding 1) — compounds #2.
4. **Audit page size** — GET /api/v1/audit returns oldest 100, no cursor params.
5. Agent binary deployed from my local build (24MB, unstripped) vs lead's
   cross-compile (16MB) — functionally identical, note for release hygiene.