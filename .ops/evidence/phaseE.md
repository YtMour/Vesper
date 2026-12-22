# Phase E — VPS fault injection acceptance (E1-E4) + closure shots

VPS 147.125.241.159, 2026-12-22 19:05–19:45 UTC. Repo state: `f2ed8e9` rootd →
`726dd41` agent/peerprobe → central image rebuilt twice (726dd41 revoke REST,
then e667423 jsonb fix).

## E0 — Deploy

| Piece | Source commit | Action | Result |
|---|---|---|---|
| vesper-rootd | f2ed8e9 | backup `.preCD`, install, restart | active; F1 re-check 1048576 |
| vesper-agent | 726dd41 | stop agent, install, start | active, `journal_seq_synced=114` |
| peerprobe | 726dd41 | install | `-raw-params` present |
| central image | 726dd41 → e667423 | docker build+save+gzip+upload+load+`compose up -d` | healthz ok both times |

Compose file: `/opt/vesper/docker-compose.yml` (project `vesper`). Deviation: first
`compose up -d` ran from a wrong `cd /opt/vesper-deploy` fallback → no-op; located
via `com.docker.compose.project.config_files` label, recreated correctly.

Agent reconnect after each central recreate: same agent_id `01a29f0f-261d…`,
`journal_seq_synced` resumed (114/116).

## E0b — session_id audit chain (726dd41 fix #1)

Dispatch canary.mark with `correlation_id=phaseE-session`:

```
seq=255 {"op":"canary.mark","peer_uid":"997:988","session_id":"phaseE-session",
         "params_redacted":"\n\u000ephaseE-session","result":"intent","kind":"intent",
         "op_id":"01a29f2c-c208-763f-b963-ec36a4e2d0d4"}
seq=256 {…same fields…,"duration_ms":3,"result":"result","kind":"result",
         "op_id":"01a29f2c-c208-763f-b963-ec36a4e2d0d4"}
```

Both records carry `session_id` — correlation_id now flows task → DispatchTask →
executor → rootdclient → audit. The phase-D three-way join is key equality.

## R3 — peerprobe raw-params (726dd41 fix #6)

```
$ peerprobe -op canary.whoami -raw-params 0affff
op=canary.whoami ok=false error_code=param_invalid
error=proto: cannot parse invalid wire-format data duration_ms=0     (exit 2)
```

Server-side decode path reached (phase C note "param_invalid unreachable via
typed client" closed). **Deviation**: no audit record — decode fails before the
intent append (server.go order: peer → registry → decode → admission → intent),
matching the code's reject-before-intent path.

## C4b — REST revoke-cert (726dd41 fix #4, sim B `01a29f1b-ef52`)

| Step | Result |
|---|---|
| POST /api/v1/agents/…/revoke-cert (cookie only) | `{"error":"csrf token mismatch"}` — **CSRF header required** |
| + `X-Vesper-CSRF` | 200 `{"agent_id":"…ef52","cert_id":"…ef54","reason":"phaseE-rest-revoke","status":"revoked"}` |
| DB | `status=revoked, revoked_at=2026-12-22 19:16:14.98+00, revoke_reason=phaseE-rest-revoke` |
| serve B (revoked cert) | agent `transport: hello rejected: cert_revoked`; central `cert revoked via REST` + `hello revoked cert` WARN |
| recovery: DB flip → issued | UPDATE 1; backoff > 15s didn't reconnect → serve restart |
| final | `control stream established journal_seq_synced=8`; REST: B connected |

psql revoke (phase C) superseded by REST; the superseded-status WHERE lesson
(lead's SQL includes issued|rotated|superseded) held — B's cert was `issued`
here, A's earlier `UPDATE 0` case covered by the widened WHERE.

## E1 — Agent restart (dispatch in the down window)

```
REST before: 3 agents (261d connected)
restart + POST canary.whoami e1-window-1 → task 01a29f25-f17f status=pending   ← agent down
19:06:33.332 central: agent disconnected
19:06:33.364 agent: stores ready → control stream established journal_seq_synced=10
19:06:33.732 central: task dispatched seq=4                                    ← pending delivered
19:06:33.735 agent: task accepted journal_seq=11
19:06:33.737 agent: task finished state=succeeded journal_seq=12 duration_ms=1
19:06:33.740 central: task result succeeded
REST after: 3 agents (no dups), 261d connected
```

Task created **during** the window stayed pending and was delivered on reconnect —
at-least-once across the restart, stronger than the expected failed/timeout.
Reconcile clean, no duplicate registration, no duplicate task.

## E2 — rootd kill -9 mid-flight (orphan intent)

### Round 1 — REST-only flood, kill at +0.59s

30 canary.mark dispatches (threads) + `kill -9 $(pidof vesper-rootd)`:

- 30 tasks fired in 0.57s, kill at t+0.591s → dispatcher had already drained:
  **31/31 succeeded, 0 orphans** (audit seq 114→174 = 30×2 records exactly)
- mark file 3 → 34 lines; stale socket captured post-kill (`srw-rw----` survives)
- systemd: `code=killed, status=9/KILL` → Scheduled restart (RestartSec=3) →
  new rootd `seq=174` resumed → peerprobe ok
- bonus: 30 unique idem keys across the crash → each executed exactly once
  (idempotency across rootd restart)

### Round 2 — peerprobe flood (-P4 staggered) + 20 REST tasks, kill at +0.15s

```
flood: 40 peerprobe marks (xargs -P4) + 20 REST dispatches; kill -9 at +0.15s
stale socket: /run/vesper/root.sock srw-rw---- (survives)
restart: active; peerprobe whoami ok (fresh socket)
```

| Metric | Value |
|---|---|
| REST outcomes | 19 failed (`Unavailable` — rootd down at invoke) + 1 `running` (i=20) |
| peerprobe | 24 ok + 16 errors, incl. `error reading from server: EOF` (the killed in-flight conn) |
| **orphan intent** | **seq=233, op=canary.mark, peer 0:0, params `e2b-probe-25`, op_id `01a29f28-0b0d-78b2-b41f-06bb9fb43aae` — intent, no result** |
| intents/results | 34/34… final scan: intents=34, results=33+… orphans=1 |
| **mark accounting** | **58 lines = 34 baseline + 24 successful marks; orphan did NOT append** ✓ |

E2.4 invariant `mark lines == successful executions` proven; orphan = crash
evidence (intent fsynced, handler killed before completion).

## E3 — Central restart (audit cursor) + the 22P02 bug

### The run

```
N0: 290 rows (143 agent_rootd)
docker restart vesper-central-1: 19:18:26.892 → healthz 19:18:39.655 (~12.8s down)
window (central down): 3× peerprobe whoami + 2× canary.mark (e3-window-1/2,
  mark lines 60/61) — rootd side healthy
agent: stream established 19:18:39.951 (journal_seq_synced=116)
19:18:43.916 agent: rootd audit shipped records=8   ← ONE batch covering the window ✓
N1: 292 (+2); rootd rows 145; dedup 145/145/145 distinct ✓
```

Cursor advance + ON CONFLICT dedup: PASS.

### The bug (found by this test, fixed in e667423)

Central log 19:18:43.921:

```
INSERT INTO "audit_logs" (…,"params_redacted",…) VALUES (…,'\n\u000be3-window-1',…)
  … ON CONFLICT ("source_event_id") DO NOTHING
ERROR: invalid input syntax for type json (SQLSTATE 22P02)  [rows:0]
→ "rootd audit batch insert" error
```

`params_redacted` is raw protojson-redaction wire bytes (leading newline + len
prefix) going into a `datatypes.JSON` (jsonb) column unencoded → PG rejects →
**the whole 8-record batch died** (seq 275-282, incl. all four e3-window mark
records) while the **audit ack still went out** (insert error doesn't block ack)
→ agent believes shipped → permanent central-side loss. Only whoami-only batches
(`{}` params) survive — which is why 282 audit seqs had only ~145 rootd rows.
canary.mark was the first destructive op with non-empty params to reach the
central audit insert; E3 was the first test to query the central table for them.

Fix (lead, e667423): json.Valid gate wraps non-JSON params as a JSON string
(round-trip preserves wire bytes) + per-record fallback insert on batch failure
+ two tests. Central image rebuilt from e667423 (one image, both fixes).

### Backfill (cursor rewind)

Tailer cursor = `rootd_audit_offset` in agent meta store
(`/var/lib/vesper/vesper.db`, table `meta(key,value)`; keys: agent_id,
central_addr, rootd_audit_offset, rootd_audit_path).

```
seq 275 line = line 276 → byte offset 54204 (was 71493)
PG before: 0 rows with target->>'seq' in 275..282
UPDATE meta SET value='54204' WHERE key='rootd_audit_offset'  (1 row)
systemctl restart vesper-agent → 19:40:52 shipped records=99 (backlog resend)
PG after: 8 rows — seq 275-282:
  275-277 whoami {}   278-279 mark intent/result "\n\u000be3-window-1"
  280-281 mark intent/result "\n\u000be3-window-2"   282 whoami {}
params_redacted now valid JSON strings (e667423 wrap) ✓
dedup integrity: 244 rows / 244 distinct source_event_id (91 dupes absorbed)
next cycle: shipped records=1 (normal)
```

## E4 — Network partition (iptables, choice recorded)

**Chosen: iptables OUTPUT DROP :8443** (surgical: agent→central gRPC only; SSH
:22 and REST :8080 unaffected; no qdisc side effects; tc netem noted as
follow-up optional).

### E4a — 12s partition (absorbed by transport)

```
baseline: /run/vesper 750 root:vesper-agent, root.sock 660 srw-rw----,
          VESPER_ROOTD_ALLOWED_UIDS=0:0,997:988
add 19:19:34.093 → del 19:19:46.105 (12s)
```

- Agent journal: **nothing** — no stream error, no reconnect; TCP retransmit
  outlasted the DROP; REST stayed `connected` throughout
- After: three-piece stat **byte-identical**, whitelist intact
- peerprobe both identities ok (`0:0`, `997:988`)

### E4b — 40s partition (forces the backoff chain)

```
add 19:20:32.553 → del 19:21:12.558 (40s)
19:20:50.171 ERROR control stream error: read tcp …: connection timed out   (+18s)
19:20:50.171 INFO  reconnecting in=1s
19:20:58.916 WARN  metrics batch send failed, will retry batch_seq=76 (no live stream)
19:21:11.173 ERROR control stream error: dial tcp 127.0.0.1:8443: i/o timeout
19:21:11.174 INFO  reconnecting in=2s
19:21:13.184 INFO  control stream established journal_seq_synced=116        (+1.6s after del)
```

Backoff 1s→2s escalation, metrics buffered during outage (batch_seq=76 retry),
reconnect 1.6s after rule removal. Three-piece + peerprobe unchanged.

Netns variant: **follow-up** (tc/iptables per brief; netns optional加分 not run).

## E deviations

1. `e2_collect2.py` shipped without its login block → 401 (my bug; curl proved
   REST fine; patched + rerun).
2. E2 round 1 kill landed after the dispatcher drained (0 orphans) — round 2's
   peerprobe flood + 0.15s kill produced the orphan.
3. i=20 task stuck `running` at collection (error set, state not converged) —
   central sweeper follow-up candidate.
4. E3 15s `records=1` stream identified: periodic rootd whoami probe by the
   agent (explains the steady audit trail).
5. vpsx.sh exec channel lost output twice + `pkill -f f23-run.sh` self-matched
   the session's own command line (killed its shell) — operational, see phaseF.
6. Param_invalid (R3) produces no audit record — code-consistent, expectation
   corrected.

## E open issues

1. **E3 bug class is fixed but ack-on-failed-insert remains**: central logs the
   batch error but the agent's ack path doesn't learn — with e667423's
   per-record fallback the window shrinks to per-record bad rows, but a
   ship-failed-ack-sent record is still lost silently. Suggest batch-result
   feedback or agent-side re-ship on RPC error.
2. i=20 `running` zombie task (sweeper should expire it).
3. Netns/tc variant of E4 not run (follow-up marker).