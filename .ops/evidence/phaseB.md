# Phase B — Linux acceptance evidence (VPS 147.125.241.159)

Date: 2026-12-22/23 (VPS clock UTC). Host `srv-493420`, Ubuntu 24.04.5, 1C/1.9G/29G,
docker 29.1.3 + compose 2.40.3. Deployed by DEPLOY teammate (agent-1) from
`D:\Github\Vesper` @ `66caa9b`.

Binaries: `.ops/bin/{vesper-agent,vesper-rootd,vesper-central}` rebuilt 02:27 local
(ELF x86-64, includes lead's reserve/admission WIP @ that time; agent+rootd are the
same binary, ADR-0011 D11). Central image built from repo source in Docker.

Commits (deploy scope):
- `9f78caa` feat(deploy): agent-side permission wiring + uninstaller
- `8fd2c14` fix(deploy): rootd unit keeps capabilities; central image chowns data dirs
- `1633dd8` fix(deploy): /run/vesper ownership via installer + tmpfiles.d, drop RuntimeDirectory
- `66caa9b` fix(deploy): rootd ReadWritePaths += /run/vesper

---

## 1. Deploy log

### 1.1 Central image

```
$ docker build -f deploy/docker/Dockerfile.central -t vesper-central:phase1 .
# first build: OK; second build after Dockerfile chown fix: OK
$ docker save -o .ops/vesper-central-phase1.tar vesper-central:phase1
$ python -m gzip .ops/vesper-central-phase1.tar        # 53.5MB image -> 14.46MB tar.gz
$ python .ops/upload_phaseB.py                          # sftp driver (see issue #6)
$ # VPS:
gunzip -c vesper-central-phase1.tar.gz | docker load
Loaded image: vesper-central:phase1
```

`docker-compose.yml` gained `image: vesper-central:phase1` alongside `build:` (CI keeps building).

### 1.2 Agent-side files uploaded to /opt/vesper/

Via `.ops/upload_phaseB.py` (python/paramiko driver; remote paths in source):

| local | remote |
|---|---|
| deploy/docker/docker-compose.yml | /opt/vesper/docker-compose.yml |
| deploy/install-agent.sh | /opt/vesper/install-agent.sh |
| scripts/uninstall-agent.sh | /opt/vesper/uninstall-agent.sh |
| deploy/systemd/vesper-rootd.service | /opt/vesper/systemd/vesper-rootd.service |
| deploy/systemd/vesper-agent.service | /opt/vesper/systemd/vesper-agent.service |
| .ops/bin/vesper-agent | /opt/vesper/vesper-agent |
| .ops/bin/vesper-rootd | /opt/vesper/vesper-rootd |
| .ops/bin/vesper-central | /opt/vesper/vesper-central |
| .ops/vesper-central-phase1.tar.gz | /opt/vesper/vesper-central-phase1.tar.gz |

LF verified on VPS (CR=0 all five text files); ELFs verified with `file`.
Binaries needed `chmod +x` after sftp (landed 644; installer checks `-x`).

### 1.3 Compose up + central crash-loop (pki volume ownership)

First `docker compose up -d` → central crash-loop:

```
{"level":"ERROR","msg":"fatal","error":"pki: mkdir /var/lib/vesper/pki: permission denied"}
```

Diagnosis: named volume `centraldata` initialized from the image's root:root
`/var/lib/vesper`; container runs `USER vesper` (uid=100 gid=101). Fix: Dockerfile
final stage `chown -R vesper:vesper /var/lib/vesper /etc/vesper` + `docker volume rm
vesper_centraldata` + reload new image. Then switched the VPS compose copy to a bind
mount (lead's preference — host-visible data dir for forensics):

```
volumes:
  - ./data/central:/var/lib/vesper      # was: centraldata:/var/lib/vesper
$ mkdir -p /opt/vesper/data/central && chown -R 100:101 /opt/vesper/data/central
healthz 200 after 2 polls
$ ls -la /opt/vesper/data/central/
drwxr-x--- ... pki                       # uid 100:101 (host shows dhcpcd:messagebus names)
```

Repo compose keeps the named volume (works with the chown'd image); the VPS copy diverges.

### 1.4 Enrollment + agent install

```
$ python3 /opt/vesper/mint_token.py       # REST login admin/admin + CSRF + POST /api/v1/enrollments
login ok, csrf=f426d6cc...
enrollment id=01a29f0e-575a-765e-8f0c-3484f2e7f3ac expires=2026-12-22T18:50:46Z
token: x8sAfxm6Y_PdSKZc-mFMSLYuo6XHnlf4mFkMtHd6frE

$ bash /opt/vesper/install-agent.sh --central 127.0.0.1:8443 --token <token> --name vps-test-01
{"level":"INFO","msg":"enrolled","agent_id":"01a29f0f-261d-7b2c-be11-3d232f01d48e",
 "cert_not_after":"2027-03-22T18:41:39Z","agent_pem":"/var/lib/vesper/agent.pem", ...}
installed: central=127.0.0.1:8443 name=vps-test-01
```

First install attempt died at `systemctl restart vesper-rootd` (issues #3/#4 below);
second attempt (unit fixed, same unspent token) enrolled cleanly.

---

## 2. Issues found & fixed during deploy

1. **installer enroll --data-dir mismatch** — binary default `/var/lib/vesper-agent`
   vs agent.env `VESPER_AGENT_DATA_DIR=/var/lib/vesper`; enroll without the flag would
   have written identity into the wrong dir (agent would report "not enrolled").
   Fixed: explicit `--data-dir /var/lib/vesper` + post-enroll chown. (9f78caa)
2. **central image volume ownership** — root:root `/var/lib/vesper` in image → named
   volume init → USER vesper can't mkdir pki. Fixed: Dockerfile chown. (8fd2c14)
3. **rootd unit empty `CapabilityBoundingSet=`** — cargo-culted from the agent unit;
   root lost CAP_DAC_OVERRIDE (mkdir under vesper-agent-owned /var/lib/vesper 0750 →
   `permission denied`) and CAP_CHOWN (ExecStartPost chgrp → EPERM). Fixed: removed
   from rootd unit (agent unit keeps it). (8fd2c14)
4. **systemd RuntimeDirectory reset** — `RuntimeDirectory=vesper` is re-applied
   (root:root 0750) on the unit's active transition AFTER ExecStartPost, wiping the
   directory chown; socket chgrp survives (contents untouched). Empirical: ExecStartPost
   chown exits 0 (`systemctl show` status=0), dir root:root immediately after; manual
   chown sticks until next restart. Fixed: drop RuntimeDirectory=, installer creates
   /run/vesper 0750 root:vesper-agent + /etc/tmpfiles.d/vesper.conf for boot. (1633dd8)
5. **ProtectSystem=strict read-only /run** — removing RuntimeDirectory= also removed
   the writable exemption → `bind: read-only file system` on socket listen.
   Fixed: `ReadWritePaths=/var/lib/vesper /run/vesper`. (66caa9b)
6. **MSYS path mangling on `vps.py put`** — wrapper rewrote `/opt/vesper/...` remote
   args into staging Windows paths; files landed under `/root/C:\Users\...`. Fixed:
   `.ops/upload_phaseB.py` driver (paths in source). Cleanup `rm /root/C:*` done.
7. **CRLF via edit tool** — the Windows edit path wrote CRLF into install-agent.sh /
   rootd.service / compose. Fixed: `tr -d '\r'` + LF guards in installer/uninstaller +
   python byte-level patchers for all subsequent edits. (9f78caa)
8. **9f78caa swept parallel-staged files** — rootd audit.go/run.go/server.go +
   frontend globals.css were staged by parallel agents; `git commit` (no pathspec)
   included them. Content intact; later commits use pathspec-limited commit.

---

## 3. Phase B verification checklist

### [1] Services active + enabled — PASS

```
$ systemctl is-active vesper-rootd vesper-agent
active
active
$ systemctl is-enabled vesper-rootd vesper-agent
enabled
enabled
```

### [2] Real file permissions — PASS

```
$ stat -c "%n | %U %G %a %A" /run/vesper /run/vesper/root.sock /var/lib/vesper \
    /var/lib/vesper/rootd /var/lib/vesper/rootd/audit /var/lib/vesper/rootd/audit/*
/run/vesper | root vesper-agent 750 drwxr-x---
/run/vesper/root.sock | root vesper-agent 660 srw-rw----
/var/lib/vesper | vesper-agent vesper-agent 750 drwxr-x---
/var/lib/vesper/rootd | root root 755 drwxr-xr-x
/var/lib/vesper/rootd/audit | root vesper-agent 2750 drwxr-s---
/var/lib/vesper/rootd/audit/audit_state.json | root vesper-agent 640 -rw-r-----
/var/lib/vesper/rootd/audit/rootd-audit-1.jsonl | root vesper-agent 640 -rw-r-----
```

Setgid inheritance proven: audit files created by rootd land `root:vesper-agent 0640`
(group read for the tailer). Data dir owner vesper-agent (agent writes its DBs);
rootd/audit subtree stays root-owned. `.reserve/` (lead's reserve feature):
`drwx--S--- root vesper-agent` under audit/.

Post-enroll ownership (installer fix d):

```
$ ls -la /var/lib/vesper/
-rw------- 1 vesper-agent vesper-agent   241 agent.key
-rw------- 1 vesper-agent vesper-agent   753 agent.pem
-rw-r--r-- 1 vesper-agent vesper-agent   611 ca.pem
-rw-r--r-- 1 vesper-agent vesper-agent 24576 metrics.db (+shm/wal)
drwxr-xr-x 3 root      root          4096 rootd        # stays root
-rw-r--r-- 1 vesper-agent vesper-agent 32768 task.db  (+shm/wal)
-rw-r--r-- 1 vesper-agent vesper-agent 36864 vesper.db (+shm/wal)
```

### [3] Binaries / identity / processes — PASS

```
$ ls -la /usr/local/bin/vesper-*
-rwxr-xr-x 1 root root 24066574 /usr/local/bin/vesper-agent
-rwxr-xr-x 1 root root 24066574 /usr/local/bin/vesper-rootd
$ id vesper-agent
uid=997(vesper-agent) gid=988(vesper-agent) groups=988(vesper-agent)
$ ps -o user,pid,comm -C vesper-agent,vesper-rootd
vesper-+   43006 vesper-agent
root       44346 vesper-rootd
```

Central (docker): `vesper-central-1 Up`, `vesper-postgres-1 Up (healthy)`.

### [4] REST: agent connected — PASS

```
$ # login (cookie jar) -> GET /api/v1/agents
{
    "id": "01a29f0f-261d-7b2c-be11-3d232f01d48e",
    "server_id": "01a29f0f-261f-703a-bb0b-ff044b1314bf",
    "protocol_version": 1,
    "status": "connected",
    "started_at": "2026-12-22T18:41:39.869732Z",
    "last_heartbeat_at": "2026-12-22T18:45:09.95466Z",
    "enrollment_id": "01a29f0e-575a-765e-8f0c-3484f2e7f3ac",
    "current_cert_id": "01a29f0f-2620-73f6-8261-66625b985e01"
}
```

### [5] Socket survives rootd restart — PASS

```
$ systemctl restart vesper-rootd && sleep 1
$ stat -c "%n | %U %G %a %A" /run/vesper /run/vesper/root.sock
/run/vesper | root vesper-agent 750 drwxr-x---
/run/vesper/root.sock | root vesper-agent 660 srw-rw----
$ runuser -u vesper-agent -- stat -c "%U %G %a" /run/vesper/root.sock
root vesper-agent 660          # agent user can traverse dir + stat socket
```

### [6] Agent degrades + recovers — PASS

rootd stopped, `canary.whoami` dispatched via REST (POST /api/v1/tasks, CSRF):

```
task 01a29f12-1575... status=failed error_code=task_failed
error_message: rootdclient: invoke canary.whoami: rpc error: code = Unavailable
  desc = connection error: ... dial unix /run/vesper/root.sock:
  connect: no such file or directory
agent journal: task accepted (journal_seq 1) -> task finished state=failed (seq 2)
```

rootd started, dispatch again:

```
task 01a29f12-355c... status=succeeded
result: {"uid":"0","gid":"0","ops":["canary.whoami"],"peerUid":"997:988",
         "hostname":"srv-493420","helperVersion":"dev"}
agent journal: task accepted (seq 3) -> task finished state=succeeded (seq 4)
```

Recovery proof beyond the task: rootd saw SO_PEERCRED `997:988` (the low-priv
agent's uid:gid) and executed as uid 0 — the full ADR-0011 lane works.

Note: the degradation signal is the task-level rootdclient Unavailable error +
failed task, not a literal `helper_unavailable` log line — the agent's helper
client is lazy (dials per invoke; no passive health ping while idle). See open issues.

### [7] Audit lane (bonus) — PASS

```
$ tail -3 /var/lib/vesper/rootd/audit/rootd-audit-1.jsonl
{"event_id":"01a29f11-...","gen":1,"seq":2,"ts":1797965079953,"op":"canary.whoami","peer_uid":"997:988","result":"result"}
{"event_id":"01a29f12-3565...","gen":1,"seq":3,...,"op":"canary.whoami","peer_uid":"997:988","result":"result"}
{"event_id":"01a29f12-5ac1...","gen":1,"seq":4,...,"op":"canary.whoami","peer_uid":"997:988","result":"result"}
agent journal: "rootd audit shipped" records=1 gen=1     # tailer forwarded to central
```

Files `root:vesper-agent 0640` (setgid inheritance), agent (group member) reads,
rootd (root) writes — single-writer discipline holds.

### [8] Env files + tmpfiles rule — PASS

```
$ ls -la /etc/vesper/
-rw-r----- 1 root vesper-agent  292 agent.env
-rw------- 1 root root          118 rootd.env
$ cat /etc/tmpfiles.d/vesper.conf
d /run/vesper 0750 root vesper-agent -
```

---

## 4. Open issues / notes

1. **`helper_unavailable` literal** — ADR-0011/agent-unit comment promise a
   `helper_unavailable` reject + `helper_healthy=false`; observed degradation
   surfaces as task-level `rootdclient: invoke ...: Unavailable` (lazy dial).
   The heartbeat's helper_healthy field was not observed flipping in the window
   (agent not restarted during the test). Owner: agent team — either a passive
   health ping or document the lazy-dial semantics.
2. **`.reserve/` mode** — observed `drwx--S--- root vesper-agent` (2700-ish +
   setgid); ADR-0011 says 0700 root. Lead's reserve feature territory — flag only.
3. **compose divergence** — VPS copy uses bind mount `./data/central:/var/lib/vesper`
   (forensics visibility); repo copy keeps named volume `centraldata` (works with
   the chown'd image). Reconcile at deploy-docs time.
4. **`vesper-central.service`** (native systemd unit) unused in phase B — central
   runs in docker. Untouched.
5. **Not committed on purpose** — `.ops/vps.py` (contains VPS root password),
   `.ops/bin/*` (92MB binaries), `.ops/*.tar*` (image), `.ops/patch_*.py` +
   `.ops/upload_*.py` (one-shot tooling). Evidence dir `.ops/evidence/` IS committed.
6. **Reboot check** — tmpfiles.d rule covers /run/vesper recreation at boot; not
   reboot-tested in this window (VPS uptime continuity preferred).
7. **MSYS `vps.py put` mangling** — any future bare `python .ops/vps.py put local
   /abs/remote` from this shell mangles the remote path; use the python driver or
   `MSYS2_ARG_CONV_EXCL` style protection.