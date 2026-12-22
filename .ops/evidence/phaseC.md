# Phase C — VPS security acceptance (C2/C3/C4)

VPS 147.125.241.159, repo @ `1c731ea`, executed 2026-12-22/23 ~18:52–19:02 UTC.
Binaries: lead's cross-compiled ELFs (`.ops/bin/{vesper-rootd,vesper-agent,peerprobe}`,
GOOS=linux amd64 trimpath) uploaded via `.ops/upload_phaseC.py`.

## C0 — Deploy

```
$ # VPS
systemctl stop vesper-agent
install -m 0755 /usr/local/bin/vesper-rootd /usr/local/bin/vesper-rootd.preC   # backup
install -m 0755 /usr/local/bin/vesper-agent /usr/local/bin/vesper-agent.preC
install -m 0755 /opt/vesper/{vesper-rootd,vesper-agent,peerprobe} /usr/local/bin/
systemctl restart vesper-rootd && systemctl start vesper-agent
```

```
-rwxr-xr-x 1 root root 10649762 /usr/local/bin/peerprobe
-rwxr-xr-x 1 root root 16384162 /usr/local/bin/vesper-agent
-rwxr-xr-x 1 root root 24066574 /usr/local/bin/vesper-agent.preC    # phase B build
-rwxr-xr-x 1 root root 10784930 /usr/local/bin/vesper-rootd
-rwxr-xr-x 1 root root 24066574 /usr/local/bin/vesper-rootd.preC
```

New rootd startup:

```
msg="vesper-rootd starting" version=dev sock=/run/vesper/root.sock
  audit_dir=/var/lib/vesper/rootd/audit gen=1 seq=40 ops="[canary.mark canary.whoami]" allowed_uids=[]
```

**Reserve setgid fix (b85b4dc) verified:**

```
$ stat -c "%n | %U %G %a %A" /var/lib/vesper/rootd/audit/.reserve
/var/lib/vesper/rootd/audit/.reserve | root vesper-agent 700 drwx------
```

Phase B observed `drwx--S---` (inherited setgid from audit dir); now plain `0700`
with the group still setgid-inherited on creation. Fix effective.

Agent reconnected (same agent_id `01a29f0f-261d…`, journal_seq_synced=4 on later
restarts), heartbeat + audit tailer + metrics flowing (evidence/cd-journals.txt).

## C2 — SO_PEERCRED matrix (peerprobe)

peerprobe: `-sock -op -params -idem -timeout`; identity from kernel SO_PEERCRED,
never the wire. Whitelist state: round 1 `allowed_uids=[]` (any), round 2
`VESPER_ROOTD_ALLOWED_UIDS=0:0,997:988` written to **/etc/vesper/rootd.env**
(installer-written file, kept across restarts; no systemd drop-in needed —
rootd.env is the rootd process env) + `systemctl restart vesper-rootd`.

### Round 1 — empty whitelist

| # | Caller | Op | Result | Verdict |
|---|---|---|---|---|
| R1.1 | root | canary.whoami | ok, `peerUid "0:0"` | PASS |
| R1.2 | runuser vesper-agent | canary.whoami | ok, `peerUid "997:988"` | PASS — same binary, kernel identity differs |
| R1.3 | setpriv nobody | canary.whoami | exit 2: `dial unix …root.sock: connect: permission denied` | PASS — **file layer blocks** (dir 750, other no-x); never reaches rootd, no audit record |
| R1.4 | root | evil.op | `error_code=op_not_found` + audit seq=47 `error:"op_not_found:evil.op"` | PASS |
| R1.5 | root | canary.mark `{"note":"c2-probe"}` | ok, `intent_persisted=true`, result `{path, bytesAppended:53, lines:1}` | PASS |
| R1.6 | root | canary.mark `{"note":123}` | exit 1, **client-side** protojson: `invalid value for string field note: 123` | PASS (note: rootd's `param_invalid` is unreachable through typed peerprobe — rejects at buildParams) |
| R1.7 | setpriv nobody | canary.mark | exit 2, same dial EACCES | PASS — mark file stays 1 line |

Intent-first audit proof (R1.5):

```
seq=48 {"op":"canary.mark","peer_uid":"0:0","params_redacted":"\n\bc2-probe","result":"intent","kind":"intent","op_id":"01a29f1b-4dbc-74f6-8174-3dd17cc27a78"}
seq=49 {"op":"canary.mark",…,"duration_ms":2,"result":"result","kind":"result","op_id":"01a29f1b-4dbc-74f6-8174-3dd17cc27a78"}
```

Mark file after R1 (backed up to `canary-marks.jsonl.bak-phaseC`):

```
-rw-r----- 1 root vesper-agent 53 canary-marks.jsonl
{"ts":1797965696,"note":"c2-probe","peer_uid":"0:0"}
```

### Round 2 — whitelist `0:0,997:988`

```
$ cat /etc/vesper/rootd.env
VESPER_ROOTD_SOCK=/run/vesper/root.sock
VESPER_ROOTD_AUDIT_DIR=/var/lib/vesper/rootd/audit
VESPER_ROOTD_ALLOWED_UIDS=0:0,997:988
```

| # | Caller | Op | Result | Verdict |
|---|---|---|---|---|
| R2.1 | root | canary.whoami | ok, `0:0` in whitelist | PASS |
| R2.2 | vesper-agent | canary.whoami | ok, `997:988` in whitelist | PASS |
| R2.3 | nobody | canary.whoami | dial EACCES (file layer, as R1.3) | PASS |
| R2.4 | root | evil.op | op_not_found (+audit seq=53) | PASS |
| R2.5 | root | canary.mark | ok, lines=2, intent/result pair seq 54/55 same op_id `01a29f1b-9cad-71c6-80b5-477f6f1aecd4` | PASS |
| R2.6 | root | canary.mark bad params | client-side protojson reject (exit 1) | PASS |
| R2.7 | nobody | canary.mark | dial EACCES | PASS — mark file stays 2 lines |

### R2b — reaching the rootd whitelist layer with nobody

File permissions (dir 750) block nobody before rootd ever sees the connection,
so the whitelist path needs the file layer opened temporarily:

```
$ chmod 755 /run/vesper && chmod 666 /run/vesper/root.sock     # temporary
$ setpriv --reuid=65534 --regid=65534 --clear-groups peerprobe -op canary.whoami
op=canary.whoami ok=false error_code=peer_denied error=peer not in whitelist   (exit 2)
$ setpriv … peerprobe -op canary.mark -params '{"note":"nobody-r2b"}'
op=canary.mark ok=false error_code=peer_denied error=peer not in whitelist     (exit 2)
$ chmod 750 /run/vesper && chmod 660 /run/vesper/root.sock     # restored, stat re-verified
```

Audit (deny records, peer_uid present, **no intent kind** — reject precedes execution):

```
seq=56 {"op":"canary.whoami","peer_uid":"65534:65534","result":"failed","error":"peer_uid_denied:65534:65534"}
seq=57 {"op":"canary.mark","peer_uid":"65534:65534","params_redacted":"\n\nnobody-r2b","result":"failed","error":"peer_uid_denied:65534:65534"}
```

Mark file after denied destructive op: **still 2 lines** — reject-before-execute
proven (no side effect from a denied canary.mark).

### Audit peer_uid comparison across rounds

| Round | nobody path | Rootd-side record |
|---|---|---|
| R1 (empty whitelist) | file layer EACCES | none (never arrives) |
| R2 (whitelist, file layer) | file layer EACCES | none |
| R2b (whitelist, file layer opened) | arrives at rootd | `peer_uid_denied:65534:65534`, result=failed, no intent |

## C3 — UDS permission matrix

```
$ stat -c "%n | %U %G %a %A" /run/vesper /run/vesper/root.sock
/run/vesper | root vesper-agent 750 drwxr-x---
/run/vesper/root.sock | root vesper-agent 660 srw-rw----
```

Dual view (agent user):

```
$ runuser -u vesper-agent -- stat -c "%n | %U %G %a %A" /run/vesper /run/vesper/root.sock
/run/vesper | root vesper-agent 750 drwxr-x---
/run/vesper/root.sock | root vesper-agent 660 srw-rw----
```

tmpfiles rule:

```
$ cat /etc/tmpfiles.d/vesper.conf
d /run/vesper 0750 root vesper-agent -
```

Stale socket (kill -9):

```
$ kill -9 $(pidof vesper-rootd)                       # pid 47493
$ ls -la /run/vesper/
srw-rw---- 1 root vesper-agent 0 root.sock            # stale file survives
$ systemctl is-active vesper-rootd
activating                                             # RestartSec=3 pending
$ sleep 4 && systemctl is-active vesper-rootd
active
$ stat -c "%n | %U %G %a" /run/vesper /run/vesper/root.sock
/run/vesper | root vesper-agent 750
/run/vesper/root.sock | root vesper-agent 660
$ peerprobe -op canary.whoami
op=canary.whoami ok=true … "peerUid":"0:0"             # fresh socket dials
```

Journal: `Main process exited, code=killed, status=9/KILL` → `Failed with result 'signal'`
→ `Scheduled restart job, restart counter is at 1` → new rootd (audit seq resumed 42).

Socket perms survive rootd restart: re-verified after every restart in C2/C4/D
(ExecStartPost chgrp+chmod 0660 + installer dir ownership).

## C4 — Certificate / enrollment matrix

Sim agents: `/opt/vesper-sim/{a,b}` data dirs, `vesper-agent enroll --data-dir` +
`serve` under nohup (own rootd sock + audit dir, heartbeat 5s). Central REST :8080.

| # | Test | Result | Verdict |
|---|---|---|---|
| C4.1 | Normal enroll (sim A, fresh token) | cert issued (leaf fp `44b7c038…`), agent `01a29f1b-ee65…`, `control stream established` | PASS |
| C4.1b | Normal enroll (sim B, fresh token) | agent `01a29f1b-ef52…`, connected | PASS |
| C4.2 | Token replay (token1 used again) | `enroll rpc: code = Unknown desc = enrollment: invalid or expired token` | PASS — max_uses=1 enforced |
| C4.3 | Cert↔agent_id binding: B serves with **A's** cert files | agent: `control stream error: transport: hello rejected: agent_id_mismatch`; central: `hello agent_id mismatch cert_agent=…ee65 hello_agent=…ef52` | PASS — SAN URI is the authority, Hello cross-check rejects |
| C4.4 | Revoked cert: `UPDATE agent_certificates SET status='revoked' WHERE agent_id=…ee65` (1st attempt `UPDATE 0` — cert was `superseded`, not `issued`, by B's re-enroll; retry without status filter → `UPDATE 1`) → A restarts | agent: `hello rejected: cert_revoked`; central: `hello revoked cert agent_id=…ee65` | PASS |
| C4.5 | Invalid cert: corrupt B's agent.pem | agent: `x509: malformed certificate` + reconnect backoff 2s→4s (fails at load, before TLS) | PASS |
| C4.6 | Expiry | `pki.LeafValidity` is a package constant (90d); no env/flag knob; CA 10y | **logically-simulated** — needs short-TTL knob or second CA to test live |
| C4.7 | Reconnect identity: `systemctl restart vesper-agent` (real agent) | same agent_id `01a29f0f-261d…`, `journal_seq_synced=4`, connected; REST count=3, no duplicate row | PASS — and its **superseded** cert still passes (superseded ≠ revoked) |

DB state (post-matrix):

```
agents: 01a29f0f-261d connected | 01a29f1b-ee65 disconnected (revoked cert) | 01a29f1b-ef52 connected
certs:  01a29f0f-2620 superseded (real, by A re-enroll)
        01a29f1b-ee68 revoked    (A, by B re-enroll then C4.4)
        01a29f1b-ef54 issued     (B)
```

### C4 findings (enrollment/controlplane semantics)

1. **Server resolution via token's server_hint** — all three agents (real + A + B)
   landed on server `vps-test-01` (minted with `server_hint:"vps-test-01"`), so the
   re-enroll supersede path fired *within* the server: A's enroll superseded the
   **real agent's** cert and flipped its row to `disconnected`; B's enroll superseded
   A's. The real agent's stream was never evicted — it kept heartbeating a
   `disconnected` row (status desync; heartbeat writes last_heartbeat_at, not status).
   Two gaps: (a) supersede doesn't evict the live stream from the registry — a stale
   agent can keep receiving dispatch on an old stream; (b) heartbeat/status never
   reconciles back to connected for a still-streaming agent.
2. **current_agent_id is write-only** — enrollment updates it, taskengine never reads
   it (see D finding 2).

## Phase C state after acceptance

- Whitelist **kept**: `/etc/vesper/rootd.env` `VESPER_ROOTD_ALLOWED_UIDS=0:0,997:988`
  (covers rootd + agent; nobody/others denied at file layer anyway).
- Mark file: 3 lines + `canary-marks.jsonl.bak-phaseC` backup.
- Sim A: revoked cert, serve in permanent cert_revoked backoff (disconnected).
  Sim B: killed after D routing diagnosis.
- Real agent: phase-C binary + `ae8a7f5` canary.mark registry fix, connected.
- Central image: rebuilt from `1c731ea` source (same tag `vesper-central:phase1`),
  reloaded, compose recreated (data survived — bind mount).
- SSH connect flakiness: two `TimeoutError` on paramiko connect → `.ops/vpsx.sh`
  retry wrapper (5 attempts, 5s sleep).

## Open issues (phase C)

1. **Re-enroll supersede doesn't evict the live stream** (C4 finding 1) — stale agent
   keeps streaming + dispatchable on a disconnected row.
2. **Heartbeat doesn't restore status=connected** for a streaming agent.
3. **C4.4 revoke has no REST endpoint** — done via `docker exec psql UPDATE`;
   integration tests do the same. `POST /api/v1/agents/:id/revoke` (or certs) wanted.
4. **C4.6 expiry untestable** — LeafValidity constant; needs `VESPER_…_LEAF_TTL`
   knob or short-lived test CA.
5. **param_invalid unreachable via peerprobe** (typed client rejects first) —
   needs a raw-wire probe to exercise rootd's decode path.
6. **taskengine routing ignores current_agent_id** — `Order("id DESC")` picks the
   newest connected agent per server (see phaseD finding 2).
## Phase C addendum (closed during phase E)

Three phase-C open issues got live-fire closures after the 726dd41/e667423
binary+image round; full captures live in phaseE.md:

| Item | Closure | Detail |
|---|---|---|
| C4.3/C4.4 revoke path | **REST revoke-cert live** (supersedes the psql UPDATE method) | 200 `{status:revoked}` + DB revoked_at/revoke_reason + agent `hello rejected: cert_revoked` + recovery via DB flip → phaseE.md §C4b |
| R3 param_invalid unreachable | **peerprobe `-raw-params 0affff`** → server-side `param_invalid` exit 2 (no audit record — reject precedes intent) | phaseE.md §R3 |
| SessionId gap (open issue #1) | **fixed in 726dd41, verified live**: audit intent/result carry `session_id=<correlation_id>` | phaseE.md §E0b |
| C4.6 expiry knob | still open (follow-up marker, short CA) | — |

## Phase C open issues — final status

1. SessionId gap → **fixed (726dd41) + live-verified** (phaseE E0b)
2. Task routing newest-agent → follow-up marker (roadmap P2)
3. Re-enroll supersede no stream evict → follow-up marker (security note)
4. No revoke REST → **fixed (726dd41) + live-verified** (phaseE C4b)
5. Expiry knob → follow-up marker
6. param_invalid unreachable → **fixed (726dd41) + live-verified** (phaseE R3)
7. Audit REST no cursor → follow-up marker (P2)
