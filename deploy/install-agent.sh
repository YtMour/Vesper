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
install -d -m 0750 -o root -g vesper-agent /var/lib/vesper
install -d -m 0755 /run/vesper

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

install -d -m 0750 -o root -g vesper-agent /var/lib/vesper/rootd/audit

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
/usr/local/bin/vesper-agent enroll --central "${CENTRAL}" --token "${TOKEN}"
systemctl start vesper-agent.service

echo "installed: central=${CENTRAL} name=${NAME}"
echo "verify:    systemctl status vesper-agent vesper-rootd && journalctl -u vesper-agent -n 20"