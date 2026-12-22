#!/usr/bin/env bash
# e2e-journey.sh — Phase 1 acceptance ⑦ journey, self-contained:
#   login -> mint enrollment token -> agent enroll (CSR/mTLS cert) ->
#   agent serve (bidi stream + heartbeat) -> rootd helper -> dispatch
#   sys.info (agent lane) + canary.whoami (root lane) -> results ->
#   audit rows (REST + rootd trail).
#
# Runs on ubuntu CI (docker PG) and locally under git-bash/MSYS.
# Exits non-zero on any failed assertion.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT=$PWD
WORK=$ROOT/.e2e
REST="http://127.0.0.1:18080"
GRPC="127.0.0.1:18443"
PG_CONTAINER=vesper-pg-e2e
PG_PORT=15433
ADMIN_PW=e2e-secret

log() { echo "[e2e] $*"; }
fail() { echo "[e2e] FAIL: $*" >&2; exit 1; }

cleanup() {
  # MSYS pkill cannot always signal native processes; powershell covers it.
  if command -v powershell >/dev/null 2>&1; then
    powershell -NoProfile -Command "Stop-Process -Name vesper-central,vesper-agent,vesper-rootd -Force -ErrorAction SilentlyContinue" >/dev/null 2>&1 || true
  fi
  pkill -f "vesper-central" >/dev/null 2>&1 || true
  pkill -f "vesper-agent" >/dev/null 2>&1 || true
  pkill -f "vesper-rootd" >/dev/null 2>&1 || true
  docker rm -f "$PG_CONTAINER" >/dev/null 2>&1 || true
  if [ "${E2E_KEEP:-}" = "1" ]; then
    echo "[e2e] E2E_KEEP=1: processes left running"
    return 0
  fi
}
trap cleanup EXIT
# Pre-clean: processes (and ports) left by a previous failed run.
cleanup
sleep 1

# --- build ----------------------------------------------------------------
log "build"
mkdir -p "$WORK/bin" "$WORK/pki" "$WORK/agent" "$WORK/rootd-audit"
# MSYS gotcha: env vars are NOT path-converted for native binaries —
# pass the Windows-style path so the Go processes see a real path.
if command -v cygpath >/dev/null 2>&1; then
  WWIN=$(cygpath -m "$WORK")
else
  WWIN=$WORK
fi
(cd backend/central && go build -o "$WORK/bin/vesper-central" ./cmd/vesper-central)
(cd backend/agent && go build -o "$WORK/bin/vesper-agent" ./cmd/vesper-agent)
cp "$WORK/bin/vesper-agent" "$WORK/bin/vesper-rootd"

# --- postgres ----------------------------------------------------------------
log "postgres ($PG_CONTAINER :$PG_PORT)"
docker rm -f "$PG_CONTAINER" >/dev/null 2>&1 || true
docker run -d --name "$PG_CONTAINER" \
  -e POSTGRES_USER=vesper -e POSTGRES_PASSWORD=vesper -e POSTGRES_DB=vesper \
  -p "$PG_PORT":5432 postgres:16-alpine >/dev/null
for i in $(seq 1 60); do
  # The entrypoint's temporary initdb server listens on the unix socket
  # only; TCP inside the container is the real readiness gate.
  if docker exec "$PG_CONTAINER" psql -h 127.0.0.1 -p 5432 -U vesper -d vesper \
       -tAc 'SELECT 1' >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
sleep 1

# --- central -------------------------------------------------------------------
log "central"
VESPER_PG_DSN="postgres://vesper:vesper@127.0.0.1:$PG_PORT/vesper?sslmode=disable" \
VESPER_PKI_DIR="$WWIN/pki" \
VESPER_REST_ADDR=":18080" VESPER_GRPC_ADDR=":18443" \
VESPER_ADMIN_NAME=admin VESPER_ADMIN_PASSWORD="$ADMIN_PW" \
VESPER_LOG_LEVEL=warn \
  "$WORK/bin/vesper-central" > "$WORK/central.log" 2>&1 &
for i in $(seq 1 30); do
  curl -sf "$REST/healthz" >/dev/null 2>&1 && break
  sleep 1
done
curl -sf "$REST/healthz" >/dev/null || fail "central never came up"

# --- login + token ---------------------------------------------------------------
log "login + enrollment token"
JAR=$WORK/cookies.txt
LOGIN=$(curl -sf -c "$JAR" -X POST "$REST/api/v1/auth/login" \
  -H 'Content-Type: application/json' \
  -d "{\"name\":\"admin\",\"password\":\"$ADMIN_PW\"}") || fail "login"
CSRF=$(echo "$LOGIN" | sed 's/.*"csrf_token":"\([^"]*\)".*/\1/')
[ -n "$CSRF" ] && [ "$CSRF" != "$LOGIN" ] || fail "csrf token"

TOKEN_RESP=$(curl -sf -b "$JAR" -X POST "$REST/api/v1/enrollments" \
  -H 'Content-Type: application/json' -H "X-Vesper-CSRF: $CSRF" \
  -d '{"server_hint":"e2e-web-01","max_uses":1}') || fail "mint token"
TOKEN=$(echo "$TOKEN_RESP" | sed 's/.*"token":"\([^"]*\)".*/\1/')
[ -n "$TOKEN" ] || fail "token value"
log "token minted"

# --- agent enroll + rootd + serve ---------------------------------------------------
log "agent enroll"
"$WORK/bin/vesper-agent" enroll \
  --central "$GRPC" --token "$TOKEN" \
  --ca "$WORK/pki/ca.crt" --data-dir "$WORK/agent" \
  || fail "enroll"

SOCK="$WWIN/root.sock"
VESPER_ROOTD_SOCK="$SOCK" VESPER_ROOTD_AUDIT_DIR="$WWIN/rootd-audit" \
  VESPER_ROOTD_ALLOW_NONROOT=1 \
  "$WORK/bin/vesper-rootd" > "$WORK/rootd.log" 2>&1 &
sleep 1

VESPER_AGENT_DATA_DIR="$WWIN/agent" \
VESPER_AGENT_CENTRAL_ADDR="$GRPC" \
VESPER_AGENT_ROOTD_SOCK="$SOCK" \
VESPER_AGENT_ROOTD_AUDIT_DIR="$WWIN/rootd-audit" \
VESPER_AGENT_HEARTBEAT_INTERVAL=3s \
VESPER_AGENT_LOG_LEVEL=warn \
  "$WORK/bin/vesper-agent" serve > "$WORK/agent.log" 2>&1 &

# --- wait for the agent stream --------------------------------------------------------
log "wait agent connected"
CONNECTED=""
for i in $(seq 1 30); do
  AGENTS=$(curl -sf -b "$JAR" "$REST/api/v1/agents" || true)
  echo "$AGENTS" | grep -q '"status":"connected"' && { CONNECTED=yes; break; }
  sleep 1
done
[ -n "$CONNECTED" ] || { tail -5 "$WORK/agent.log"; fail "agent never connected"; }
SID=$(echo "$AGENTS" | sed 's/.*"server_id":"\([^"]*\)".*/\1/')
log "agent connected (server $SID)"

# --- dispatch sys.info (agent lane) ------------------------------------------------------
dispatch() { # op idem
  curl -sf -b "$JAR" -X POST "$REST/api/v1/tasks" \
    -H 'Content-Type: application/json' -H "X-Vesper-CSRF: $CSRF" \
    -d "{\"scope_server_id\":\"$SID\",\"op\":\"$1\",\"params\":{},\"idempotency_key\":\"$2\"}"
}
dispatch sys.info "e2e-info-$$" >/dev/null || fail "dispatch sys.info"
dispatch canary.whoami "e2e-canary-$$" >/dev/null || fail "dispatch canary.whoami"

# --- poll results --------------------------------------------------------------------------
log "poll task results"
PY=$(command -v python3 || command -v python)
for i in $(seq 1 20); do
  sleep 2
  TASKS=$(curl -sf -b "$JAR" "$REST/api/v1/tasks?limit=50")
  if echo "$TASKS" | "$PY" -c "
import json,sys
items=json.load(sys.stdin)['items']
info=[t for t in items if t['op']=='sys.info']
canary=[t for t in items if t['op']=='canary.whoami']
sys.exit(0 if info and info[0]['status']=='succeeded' and canary and canary[0]['status']=='succeeded' else 1)
" 2>/dev/null; then
    break
  fi
done
if ! echo "$TASKS" | "$PY" -c "
import json,sys
items=json.load(sys.stdin)['items']
info=[t for t in items if t['op']=='sys.info']
canary=[t for t in items if t['op']=='canary.whoami']
sys.exit(0 if info and info[0]['status']=='succeeded' and canary and canary[0]['status']=='succeeded' else 1)
" 2>/dev/null; then
  echo "--- tasks dump:"
  echo "$TASKS" | head -c 900
  echo
  echo "--- agent.log tail:"; tail -5 "$WORK/agent.log" 2>/dev/null
  echo "--- central.log tail:"; tail -5 "$WORK/central.log" 2>/dev/null
  fail "tasks did not succeed"
fi
log "sys.info + canary.whoami succeeded"

# --- audit ------------------------------------------------------------------------------
log "audit rows"
sleep 6 # tailer ships the rootd trail every 5s
AUDIT=$(curl -sf -b "$JAR" "$REST/api/v1/audit?limit=100")
echo "$AUDIT" | grep -q '"action":"post.tasks"' || fail "REST audit row (post.tasks)"
echo "$AUDIT" | grep -q 'rootd_jsonl' || fail "rootd audit trail shipped"
log "REST audit + rootd trail present"

echo
log "E2E JOURNEY PASSED"