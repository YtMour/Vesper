#!/usr/bin/env bash
# install-agent.sh — Vesper agent-side installer (P1).
#
# Installs the low-privilege agent + root Helper on a managed server:
#   vesper-agent user/group, /usr/local/bin binaries, systemd units ×2,
#   /etc/vesper env files, socket group wiring, enrollment, health check.
#
# Idempotency contract (M2.1.1 §三):
#   - user/group/dirs: getent/install -d guards, never duplicate;
#   - rootd.env ALLOWED_UIDS: derived from the REAL agent uid:gid every run
#     (0:0 + agent pair) — no hardcoded 997:988;
#   - enrollment: SKIPPED when /var/lib/vesper/agent.pem + agent.key already
#     exist (re-running must not mint a second agent identity); --force-enroll
#     overrides;
#   - agent.key/ca.pem/DBs: chowned to vesper-agent after enroll (existing
#     identity survives re-runs);
#   - health check at the end: both units active + socket owner/group/mode +
#     agent control-stream log line.
#
# Usage (as root on the target server):
#   ./install-agent.sh --central central.example.com:8443 --token <enroll-token> [--name <server-name>]
#
# Prerequisites:
#   - vesper-agent + vesper-rootd binaries built for the target arch
#     (copied next to this script or into /usr/local/bin already)
#   - systemd, an enrollment token minted in the Central UI
#
# > 待确认: P1 shell installer; the packaged installer (checksums, rollback,
# distro detection) lands with the deploy chunk.
set -euo pipefail

CENTRAL=""
TOKEN=""
NAME="$(hostname -f 2>/dev/null || hostname)"
FORCE_ENROLL=0
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --central) CENTRAL="$2"; shift 2 ;;
    --token)   TOKEN="$2"; shift 2 ;;
    --name)    NAME="$2"; shift 2 ;;
    --force-enroll) FORCE_ENROLL=1; shift ;;
    *) echo "unknown flag $1" >&2; exit 2 ;;
  esac
done

# Token is required only for a fresh enrollment; a re-run over an enrolled
# host may omit it entirely.
[[ -n "$CENTRAL" ]] || { echo "usage: install-agent.sh --central HOST:PORT [--token TOKEN] [--name NAME] [--force-enroll]" >&2; exit 2; }
if [[ -z "$TOKEN" && $FORCE_ENROLL -eq 0 && ! -f /var/lib/vesper/agent.pem ]]; then
  echo "usage: --token required for first enrollment (or --force-enroll on an enrolled host)" >&2
  exit 2
fi
[[ $EUID -eq 0 ]] || { echo "must run as root" >&2; exit 1; }

# --- LF guard: CRLF breaks bash parsing here and systemd unit parsing -----
for _f in "${BASH_SOURCE[0]}" "${HERE}/systemd/vesper-rootd.service" "${HERE}/systemd/vesper-agent.service"; do
  if [[ -f "$_f" ]] && grep -q $'\r' "$_f"; then
    echo "CRLF line endings in ${_f} — fix: tr -d '\\r' < ${_f} > ${_f}.lf && mv ${_f}.lf ${_f}" >&2
    exit 1
  fi
done
unset _f

AGENT_BIN="${HERE}/vesper-agent"
ROOTD_BIN="${HERE}/vesper-rootd"
[[ -x "$AGENT_BIN" ]] || { echo "missing $AGENT_BIN" >&2; exit 1; }
[[ -x "$ROOTD_BIN" ]] || ROOTD_BIN="$AGENT_BIN" # single-binary fallback: root-serve subcommand

# --- user/group ----------------------------------------------------------------
if ! getent group vesper-agent >/dev/null; then
  groupadd --system vesper-agent
fi
if ! id vesper-agent >/dev/null 2>&1; then
  useradd --system --gid vesper-agent --home-dir /var/lib/vesper --shell /usr/sbin/nologin vesper-agent
fi

# --- directories ---------------------------------------------------------------
install -d -m 0755 /etc/vesper
# Agent user OWNS its data dir: enroll + serve write the SQLite DBs here.
install -d -m 0750 -o vesper-agent -g vesper-agent /var/lib/vesper
# root:vesper-agent 0750 so the agent can reach root.sock; tmpfiles.d
# recreates it at boot (the rootd unit dropped RuntimeDirectory= -- see
# the unit comment: systemd resets runtime-dir ownership post-ExecStartPost).
install -d -m 0750 -o root -g vesper-agent /run/vesper
printf 'd /run/vesper 0750 root vesper-agent -\n' > /etc/tmpfiles.d/vesper.conf
systemd-tmpfiles --create /etc/tmpfiles.d/vesper.conf 2>/dev/null || true

# --- binaries ------------------------------------------------------------------
install -m 0755 "$AGENT_BIN" /usr/local/bin/vesper-agent
if [[ "$ROOTD_BIN" != "$AGENT_BIN" ]]; then
  install -m 0755 "$ROOTD_BIN" /usr/local/bin/vesper-rootd
fi

# --- env files -------------------------------------------------------------------
cat > /etc/vesper/agent.env <<EOF
VESPER_AGENT_DATA_DIR=/var/lib/vesper
VESPER_AGENT_CENTRAL_ADDR=${CENTRAL}
VESPER_AGENT_ROOTD_SOCK=/run/vesper/root.sock
VESPER_AGENT_ROOTD_AUDIT_DIR=/var/lib/vesper/rootd/audit
VESPER_AGENT_HEARTBEAT_INTERVAL=15s
VESPER_AGENT_METRICS_INTERVAL=15s
VESPER_AGENT_METRICS_BATCH_INTERVAL=30s
EOF
chmod 0640 /etc/vesper/agent.env
chown root:vesper-agent /etc/vesper/agent.env

# ALLOWED_UIDS derived from the REAL agent uid:gid (M2.1.1 §二.5): rootd
# whitelists the SO_PEERCRED pair, so a fresh deploy must carry whatever
# useradd picked — never a hardcoded 997:988.
AGENT_UID="$(id -u vesper-agent)"
AGENT_GID="$(id -g vesper-agent)"
cat > /etc/vesper/rootd.env <<EOF
VESPER_ROOTD_SOCK=/run/vesper/root.sock
VESPER_ROOTD_AUDIT_DIR=/var/lib/vesper/rootd/audit
VESPER_ROOTD_ALLOWED_UIDS=0:0,${AGENT_UID}:${AGENT_GID}
EOF
chmod 0600 /etc/vesper/rootd.env

# Setgid: files rootd creates inside audit/ inherit group vesper-agent,
# so 0640 root:vesper-agent audit lines stay group-readable for the agent
# tailer (ADR-0011 audit file discipline).
install -d -m 2750 -o root -g vesper-agent /var/lib/vesper/rootd/audit

# --- systemd units ---------------------------------------------------------------
install -m 0644 "${HERE}/systemd/vesper-rootd.service" /etc/systemd/system/vesper-rootd.service
install -m 0644 "${HERE}/systemd/vesper-agent.service" /etc/systemd/system/vesper-agent.service
systemctl daemon-reload
systemctl enable vesper-rootd.service vesper-agent.service
systemctl restart vesper-rootd.service

# --- enrollment --------------------------------------------------------------------
# Idempotent: an enrolled host keeps its identity unless --force-enroll.
NEEDS_ENROLL=0
if [[ $FORCE_ENROLL -eq 1 ]]; then
  NEEDS_ENROLL=1
elif [[ ! -f /var/lib/vesper/agent.pem || ! -f /var/lib/vesper/agent.key ]]; then
  NEEDS_ENROLL=1
else
  echo "enrollment: existing identity kept (/var/lib/vesper/agent.pem) — pass --force-enroll to re-enroll"
fi

if [[ $NEEDS_ENROLL -eq 1 ]]; then
  [[ -n "$TOKEN" ]] || { echo "stage: enrollment — --token required (first enrollment)" >&2; exit 1; }
  systemctl stop vesper-agent.service || true
  # Server name: the enrollment token carries it (minted in the Central UI);
  # --name is advisory only (printed for the operator).
  echo "enrolling as: ${NAME}"
  # --data-dir is explicit: the binary default (/var/lib/vesper-agent) differs
  # from the deployed VESPER_AGENT_DATA_DIR=/var/lib/vesper in agent.env.
  # The token rides a CLI flag (single-use, short TTL, consumed on success);
  # the script never echoes it and no log line carries it.
  /usr/local/bin/vesper-agent enroll --central "${CENTRAL}" --token "${TOKEN}" --data-dir /var/lib/vesper

  # Enroll ran as root: hand identity material + DBs to the agent user.
  # maxdepth 1 — the rootd/audit subtree stays root-owned (single-writer).
  find /var/lib/vesper -maxdepth 1 -type f \
    \( -name 'agent.pem' -o -name 'agent.key' -o -name 'ca.pem' -o -name '*.db*' \) \
    -exec chown vesper-agent:vesper-agent {} +
  chown vesper-agent:vesper-agent /var/lib/vesper
fi

systemctl restart vesper-agent.service

# --- health check -------------------------------------------------------------------
# M2.1.1 §三: an install without a live check is not an install.
echo "health: waiting for vesper-rootd + vesper-agent"
for i in $(seq 1 15); do
  R="$(systemctl is-active vesper-rootd.service 2>/dev/null || true)"
  A="$(systemctl is-active vesper-agent.service 2>/dev/null || true)"
  [[ "$R" == "active" && "$A" == "active" ]] && break
  sleep 1
done
[[ "$R" == "active" ]] || { echo "health: FAILED vesper-rootd ($R)" >&2; exit 1; }
[[ "$A" == "active" ]] || { echo "health: FAILED vesper-agent ($A)" >&2; exit 1; }
echo "health: units active (rootd=$R agent=$A)"

# Socket permissions (M2.1.1 §二.6): owner root, group vesper-agent, mode 0660.
SOCK=/run/vesper/root.sock
if [[ -S "$SOCK" ]]; then
  SOCK_OWNER="$(stat -c '%U' "$SOCK")"
  SOCK_GROUP="$(stat -c '%G' "$SOCK")"
  SOCK_MODE="$(stat -c '%a' "$SOCK")"
  echo "health: socket owner=${SOCK_OWNER} group=${SOCK_GROUP} mode=${SOCK_MODE}"
  [[ "$SOCK_OWNER" == "root" && "$SOCK_GROUP" == "vesper-agent" && "$SOCK_MODE" == "660" ]] \
    || { echo "health: FAILED socket permissions" >&2; exit 1; }
else
  echo "health: FAILED — $SOCK missing" >&2
  exit 1
fi

# Control stream: the agent must have established (or be establishing) the
# mTLS stream; give it a moment on a cold boot.
for i in $(seq 1 10); do
  if journalctl -u vesper-agent.service --no-pager -n 50 2>/dev/null | grep -q 'control stream established'; then
    echo "health: control stream established"
    break
  fi
  [[ $i -eq 10 ]] && echo "health: WARN — no control-stream line yet (check journalctl -u vesper-agent)"
  sleep 1
done

echo "installed: central=${CENTRAL} name=${NAME} allowed_uids=0:0,${AGENT_UID}:${AGENT_GID}"
echo "verify:    systemctl status vesper-agent vesper-rootd && journalctl -u vesper-agent -n 20"