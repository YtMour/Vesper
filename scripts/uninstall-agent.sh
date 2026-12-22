#!/usr/bin/env bash
# uninstall-agent.sh — Vesper agent-side uninstaller (P1).
#
# Removes the low-privilege agent + root Helper installed by install-agent.sh:
#   systemd units, binaries, env files, /run/vesper, vesper-agent user/group.
# /var/lib/vesper (SQLite DBs, key material, rootd audit) is KEPT unless
# --purge is given.
#
# Usage (as root on the target server):
#   ./uninstall-agent.sh          # keep /var/lib/vesper
#   ./uninstall-agent.sh --purge  # also remove /var/lib/vesper
#
# Idempotent: every removal step tolerates an already-clean system.
set -euo pipefail

PURGE=0
for arg in "$@"; do
  case "$arg" in
    --purge) PURGE=1 ;;
    *) echo "usage: uninstall-agent.sh [--purge]" >&2; exit 2 ;;
  esac
done

[[ $EUID -eq 0 ]] || { echo "must run as root" >&2; exit 1; }

# --- LF guard: same discipline as install-agent.sh -------------------------
if [[ -f "${BASH_SOURCE[0]}" ]] && grep -q $'\r' "${BASH_SOURCE[0]}"; then
  echo "CRLF line endings in ${BASH_SOURCE[0]} — fix: tr -d '\\r' < ${BASH_SOURCE[0]} > ${BASH_SOURCE[0]}.lf && mv ${BASH_SOURCE[0]}.lf ${BASH_SOURCE[0]}" >&2
  exit 1
fi

# --- services ----------------------------------------------------------------
systemctl disable --now vesper-agent.service vesper-rootd.service 2>/dev/null || true
systemctl stop vesper-agent.service vesper-rootd.service 2>/dev/null || true

rm -f /etc/systemd/system/vesper-agent.service /etc/systemd/system/vesper-rootd.service
systemctl daemon-reload
systemctl reset-failed vesper-agent.service vesper-rootd.service 2>/dev/null || true

# --- binaries ------------------------------------------------------------------
rm -f /usr/local/bin/vesper-agent /usr/local/bin/vesper-rootd

# --- env files -----------------------------------------------------------------
rm -f /etc/vesper/agent.env /etc/vesper/rootd.env
rmdir /etc/vesper 2>/dev/null || true

# --- runtime dir + tmpfiles rule -------------------------------------------------------
rm -f /etc/tmpfiles.d/vesper.conf
rm -rf /run/vesper

# --- user / group ----------------------------------------------------------------
userdel vesper-agent 2>/dev/null || true
groupdel vesper-agent 2>/dev/null || true

# --- data (optional) ---------------------------------------------------------------
if [[ $PURGE -eq 1 ]]; then
  rm -rf /var/lib/vesper
  echo "purged: /var/lib/vesper"
fi

echo "uninstalled agentside$( [[ $PURGE -eq 1 ]] || echo ' (kept /var/lib/vesper; --purge to remove)')"