#!/usr/bin/env bash
# install-agent.sh — Vesper agent-side installer (P1).
#
# Installs the low-privilege agent + root Helper on a managed server:
#   vesper-agent user/group, /usr/local/bin binaries, systemd units ×2,
#   /etc/vesper env files, socket group wiring, enrollment.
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
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --central) CENTRAL="$2"; shift 2 ;;
    --token)   TOKEN="$2"; shift 2 ;;
    --name)    NAME="$2"; shift 2 ;;
    *) echo "unknown flag $1" >&2; exit 2 ;;
  esac
done

[[ -n "$CENTRAL" && -n "$TOKEN" ]] || { echo "usage: install-agent.sh --central HOST:PORT --token TOKEN [--name NAME]" >&2; exit 2; }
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

cat > /etc/vesper/rootd.env <<'EOF'
VESPER_ROOTD_SOCK=/run/vesper/root.sock
VESPER_ROOTD_AUDIT_DIR=/var/lib/vesper/rootd/audit
VESPER_ROOTD_ALLOWED_UIDS=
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
systemctl stop vesper-agent.service || true
# Server name: the enrollment token carries it (minted in the Central UI);
# --name is advisory only (printed for the operator).
echo "enrolling as: ${NAME}"
# --data-dir is explicit: the binary default (/var/lib/vesper-agent) differs
# from the deployed VESPER_AGENT_DATA_DIR=/var/lib/vesper in agent.env.
/usr/local/bin/vesper-agent enroll --central "${CENTRAL}" --token "${TOKEN}" --data-dir /var/lib/vesper

# Enroll ran as root: hand identity material + DBs to the agent user.
# maxdepth 1 — the rootd/audit subtree stays root-owned (single-writer).
find /var/lib/vesper -maxdepth 1 -type f \
  \( -name 'agent.pem' -o -name 'agent.key' -o -name 'ca.pem' -o -name '*.db*' \) \
  -exec chown vesper-agent:vesper-agent {} +
chown vesper-agent:vesper-agent /var/lib/vesper

systemctl start vesper-agent.service

echo "installed: central=${CENTRAL} name=${NAME}"
echo "verify:    systemctl status vesper-agent vesper-rootd && journalctl -u vesper-agent -n 20"