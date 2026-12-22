#!/usr/bin/env bash
# g-phase.sh — Vesper Phase G resource-stability sampler.
#
# Runs ON the managed server (as root). Samples one named state:
#   idle        — connected, nothing else happening
#   longconn    — connected + heartbeats flowing (same as idle after warmup)
#   collecting  — metrics ingestion active
#   executing   — N canary.whoami dispatches in flight
#   sustained   — after the executing phase has run for a sustained window
#
# Per state it prints one JSON line with:
#   agent/rootd RSS + CPU% over a window, central+postgres container mem/CPU,
#   pg_stat_activity connection count, rootd audit line counts + reserve
#   stats, and (with --latency N) task dispatch latency min/avg/max ms.
#
# Usage:
#   ./g-phase.sh <label> [--latency N] [--window SECS] [--server-id UUID]
#
# Env:
#   VESPER_REST   REST base (default http://127.0.0.1:8080)
#   VESPER_TOKEN  bearer token (or cookie jar via VESPER_COOKIE)
#   VESPER_COOKIE path to cookie jar for session auth
set -euo pipefail

LABEL="${1:?usage: g-phase.sh <label> [--latency N] [--window SECS] [--server-id UUID]}"
shift || true
LATENCY=0
WINDOW=5
SERVER_ID="${VESPER_SERVER_ID:-}"
REST="${VESPER_REST:-http://127.0.0.1:8080}"
AUDIT_DIR="${VESPER_AUDIT_DIR:-/var/lib/vesper/rootd/audit}"
PG_CONTAINER="${VESPER_PG_CONTAINER:-vesper-postgres-1}"
CENTRAL_CONTAINER="${VESPER_CENTRAL_CONTAINER:-vesper-central-1}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --latency) LATENCY="$2"; shift 2 ;;
    --window) WINDOW="$2"; shift 2 ;;
    --server-id) SERVER_ID="$2"; shift 2 ;;
    *) echo "unknown flag $1" >&2; exit 2 ;;
  esac
done

# curl auth args (token or cookie jar)
CURL_AUTH=()
if [[ -n "${VESPER_TOKEN:-}" ]]; then
  CURL_AUTH=(-H "Authorization: Bearer ${VESPER_TOKEN}")
elif [[ -n "${VESPER_COOKIE:-}" ]]; then
  CURL_AUTH=(-b "${VESPER_COOKIE}")
  # deploy patch: POST routes need the CSRF header; re-login to mint one
  _CSRF=$(curl -s -c "${VESPER_COOKIE}" -b "${VESPER_COOKIE}" -X POST "${REST}/api/v1/auth/login" \
    -H 'Content-Type: application/json' -d '{"name":"admin","password":"admin"}' \
    | sed -n 's/.*"csrf_token":"\([^"]*\)".*/\1/p')
  CURL_AUTH=(-b "${VESPER_COOKIE}" -H "X-Vesper-CSRF: ${_CSRF}")
fi

rss_kb() { # pid
  local pid; pid=$(pidof "$1" | awk '{print $1}')
  [[ -n "$pid" ]] && awk '/^VmRSS:/{print $2}' "/proc/$pid/status" 2>/dev/null || echo 0
}

# percent of one core over window: jiffies delta / (CLK_TCK * seconds) * 100
pct_cpu() { # pid window
  local pid="$1" w="$2"
  local pidnum; pidnum=$(pidof "$pid" | awk '{print $1}')
  [[ -z "$pidnum" ]] && { echo 0; return; }
  local hz c1 c2
  hz=$(getconf CLK_TCK)
  c1=$(awk '{print $14+$15}' "/proc/$pidnum/stat")
  sleep "$w"
  c2=$(awk '{print $14+$15}' "/proc/$pidnum/stat")
  local dt=$((c2 - c1))
  awk -v dt="$dt" -v hz="$hz" -v w="$w" 'BEGIN{printf "%.2f", dt*100.0/(hz*w)}'
}

docker_mem() { # container
  docker stats --no-stream --format '{{.MemUsage}}|{{.CPUPerc}}' "$1" 2>/dev/null || echo "n/a|n/a"
}

db_conns() {
  docker exec "$PG_CONTAINER" psql -U vesper -d vesper -tAc \
    "select count(*) from pg_stat_activity where datname='vesper'" 2>/dev/null || echo "?"
}

audit_counts() {
  local gens=0 marks=0 reserve_bytes=0
  if [[ -d "$AUDIT_DIR" ]]; then
    gens=$(cat "$AUDIT_DIR"/rootd-audit-*.jsonl 2>/dev/null | wc -l || echo 0)
    marks=$(wc -l < "$AUDIT_DIR/canary-marks.jsonl" 2>/dev/null || echo 0)
    reserve_bytes=$(stat -c %s "$AUDIT_DIR/.reserve/events.jsonl" 2>/dev/null || echo 0)
  fi
  echo "{\"audit_lines\":$gens,\"mark_lines\":$marks,\"reserve_file_bytes\":$reserve_bytes}"
}

# dispatch one canary.whoami task and poll to terminal state; print latency ms
dispatch_latency_ms() {
  local server_id="$1"
  local resp task_id t0 t1 status
  resp=$(curl -sf -X POST "$REST/api/v1/tasks" "${CURL_AUTH[@]}" \
    -H 'Content-Type: application/json' \
    -d "{\"scope_server_id\":\"$server_id\",\"op\":\"canary.whoami\",\"params\":{},\"idempotency_key\":\"g-$LABEL-$RANDOM-$RANDOM\",\"correlation_id\":\"g-$LABEL\",\"timeout\":30}")
  task_id=$(echo "$resp" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -1)
  [[ -n "$task_id" ]] || { echo "-1"; return; }
  t0=$(date +%s%3N)
  for _ in $(seq 1 150); do
    status=$(curl -sf "$REST/api/v1/tasks/$task_id" "${CURL_AUTH[@]}" | sed -n 's/.*"status":"\([^"]*\)".*/\1/p')
    case "$status" in
      succeeded|failed|expired|cancelled) t1=$(date +%s%3N); echo $((t1 - t0)); return ;;
    esac
    sleep 0.2
  done
  echo "-2"
}

# ---- sample ---------------------------------------------------------------
AGENT_RSS=$(rss_kb vesper-agent)
ROOTD_RSS=$(rss_kb vesper-rootd)
AGENT_CPU=$(pct_cpu vesper-agent "$WINDOW")
ROOTD_CPU=$(pct_cpu vesper-rootd "$WINDOW")
CENTRAL_STATS=$(docker_mem "$CENTRAL_CONTAINER")
PG_STATS=$(docker_mem "$PG_CONTAINER")
CONNS=$(db_conns)

LAT_JSON="[]"
if (( LATENCY > 0 )) && [[ -n "$SERVER_ID" ]]; then
  # sequential dispatches, collect latencies
  declare -a LATS=()
  for i in $(seq 1 "$LATENCY"); do
    ms=$(dispatch_latency_ms "$SERVER_ID")
    LATS+=("$ms")
  done
  LAT_JSON=$(printf '%s\n' "${LATS[@]}" | sort -n | awk '
    {a[NR]=$1; s+=$1}
    END{
      if (NR==0) print "[]";
      else {
        n=NR; min=a[1]; max=a[n];
        printf "{\"n\":%d,\"min_ms\":%d,\"avg_ms\":%.1f,\"max_ms\":%d,\"all\":[", n, min, s/n, max;
        for(i=1;i<=n;i++) printf "%s%s", (i>1?",":""), a[i];
        print "]}"
      }
    }')
fi

printf '{"label":"%s","ts":"%s","agent_rss_kb":%s,"agent_cpu_pct":%s,"rootd_rss_kb":%s,"rootd_cpu_pct":%s,"central":"%s","postgres":"%s","pg_conns":"%s","audit":%s,"latency":%s}\n' \
  "$LABEL" "$(date -u +%FT%TZ)" \
  "$AGENT_RSS" "$AGENT_CPU" "$ROOTD_RSS" "$ROOTD_CPU" \
  "${CENTRAL_STATS//|/ }" "${PG_STATS//|/ }" "$CONNS" \
  "$(audit_counts)" "$LAT_JSON"