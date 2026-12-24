#!/usr/bin/env bash
# install-central.sh — Vesper Central installer (idempotent, M2.1.1).
#
# Installs the control plane on a managed server:
#   vesper user/group, /usr/local/bin binary, systemd unit, /etc/vesper env
#   + master key, PostgreSQL role/database, directories, health check.
#
# Usage (as root on the central server):
#   ./install-central.sh --pg-password <pw> [--admin-name admin] [--admin-password <pw>]
#   ./install-central.sh --pg-dsn 'postgres://user:pass@host:5432/vesper?sslmode=disable'
#
# Idempotency contract (M2.1.1 §三):
#   - user/group/dirs: getent/install -d guards, never duplicate;
#   - master.key: generated ONCE, never overwritten (existing key wins);
#   - central.env: preserved when present (re-running does NOT reset the
#     admin password or DSN); --reconfigure-central-env forces a rewrite;
#     --grpc-public binds gRPC to :8443 + public SAN (+ ufw allow 8443) so
#     remote agents can dial in; default is loopback-only (same-host agents);
#   - PG role/database: CREATE ... IF NOT EXISTS semantics via catalog check;
#   - service: daemon-reload + enable + restart (safe on a running stack);
#   - health check at the end: healthz 200 + admin login 200.
#
# Secrets discipline:
#   - the admin password and PG password arrive as flags/env, land only in
#     /etc/vesper/central.env (0640 root:vesper) and master.key (0600
#     vesper:vesper); a generated admin password is written to
#     /root/.vesper-admin-creds (0600) ONCE and echoed to stdout once;
#   - no secret is echoed by the unit, the env template log, or healthz.
#
# > 待确认: P1 shell installer; packaged installer (checksums, rollback,
# distro detection) lands with the deploy chunk (same note as install-agent).
set -euo pipefail

CENTRAL_DIR=/var/lib/vesper-central
ETC_DIR=/etc/vesper
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

PG_PASSWORD=""
PG_DSN=""
ADMIN_NAME="admin"
ADMIN_PASSWORD=""
RECONFIGURE_ENV=0
GRPC_PUBLIC=0
PUBLIC_SAN=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --pg-password) PG_PASSWORD="$2"; shift 2 ;;
    --pg-dsn)      PG_DSN="$2"; shift 2 ;;
    --admin-name)  ADMIN_NAME="$2"; shift 2 ;;
    --admin-password) ADMIN_PASSWORD="$2"; shift 2 ;;
    --reconfigure-central-env) RECONFIGURE_ENV=1; shift ;;
    --grpc-public)  GRPC_PUBLIC=1; shift ;;
    --public-san)   PUBLIC_SAN="$2"; shift 2 ;;
    *) echo "unknown flag $1" >&2; exit 2 ;;
  esac
done

# Remote-connection mode (M2.1.2 task A): explicit, never implicit.
# Default (no flag): gRPC on 127.0.0.1:8443 — same-host agents only, the
# public surface stays ufw 22+443. --grpc-public: gRPC on :8443 (all
# interfaces) so remote agents can dial in, plus the public SAN so their
# TLS verification passes, plus ufw allow 8443. --public-san overrides the
# auto-detected address (comma separated IPs/DNS names).
GRPC_ADDR="127.0.0.1:8443"
if [[ $GRPC_PUBLIC -eq 1 ]]; then
  GRPC_ADDR=":8443"
  if [[ -z "$PUBLIC_SAN" ]]; then
    PUBLIC_SAN="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<NF;i++) if($i=="src") print $(i+1)}' | head -1)"
  fi
  [[ -n "$PUBLIC_SAN" ]] || { echo "stage: env — --grpc-public without a detectable address: pass --public-san IP[,DNS...]" >&2; exit 1; }
fi

[[ $EUID -eq 0 ]] || { echo "stage: preflight — must run as root" >&2; exit 1; }
[[ -n "$PG_DSN" || -n "$PG_PASSWORD" ]] || {
  echo "usage: install-central.sh (--pg-password PW | --pg-dsn URL) [--admin-name N] [--admin-password PW] [--reconfigure-central-env] [--grpc-public] [--public-san IP[,DNS...]]" >&2
  exit 2
}

# --- stage: preflight (binary + LF guard) ------------------------------------
CENTRAL_BIN="${HERE}/vesper-central"
[[ -x "$CENTRAL_BIN" ]] || { echo "stage: preflight — missing ${CENTRAL_BIN}" >&2; exit 1; }
for _f in "${BASH_SOURCE[0]}" "${HERE}/systemd/vesper-central.service"; do
  if [[ -f "$_f" ]] && grep -q $'\r' "$_f"; then
    echo "stage: preflight — CRLF in ${_f}: tr -d '\\r' < ${_f} > ${_f}.lf && mv ${_f}.lf ${_f}" >&2
    exit 1
  fi
done
unset _f

# --- stage: user/group ---------------------------------------------------------
if ! getent group vesper >/dev/null; then
  groupadd --system vesper
  echo "stage: user — created group vesper"
fi
if ! id vesper >/dev/null 2>&1; then
  useradd --system --gid vesper --home-dir "$CENTRAL_DIR" --shell /usr/sbin/nologin vesper
  echo "stage: user — created user vesper"
fi

# --- stage: directories ----------------------------------------------------------
install -d -m 0755 "$ETC_DIR"
install -d -m 0750 -o vesper -g vesper "$CENTRAL_DIR"
install -d -m 0750 -o vesper -g vesper "$CENTRAL_DIR/pki"
# Existing tree (in-place upgrade to the non-root unit): the pki/ subtree
# (ca.key, server leaf) must be readable by the central process, which now
# runs as vesper. Recursive chown is safe — this tree is central-exclusive.
chown -R vesper:vesper "$CENTRAL_DIR"

# --- stage: master key (generated ONCE) -------------------------------------------
MASTER_KEY_FILE="$ETC_DIR/master.key"
if [[ ! -f "$MASTER_KEY_FILE" ]]; then
  openssl rand -hex 32 > "$MASTER_KEY_FILE"
  echo "stage: master-key — generated $MASTER_KEY_FILE"
else
  echo "stage: master-key — kept existing $MASTER_KEY_FILE"
fi
chown vesper:vesper "$MASTER_KEY_FILE"
chmod 0600 "$MASTER_KEY_FILE"

# --- stage: postgres role + database ----------------------------------------------
# Local socket install (--pg-password): vesper role + vesper db, catalog-guarded.
# Remote DSN (--pg-dsn): the database is assumed provisioned; nothing to do.
if [[ -n "$PG_PASSWORD" ]]; then
  command -v psql >/dev/null 2>&1 || { echo "stage: postgres — psql missing (use --pg-dsn for a remote DB)" >&2; exit 1; }
  PG_ADMIN=(sudo -u postgres psql -v ON_ERROR_STOP=1 -d postgres)
  if ! "${PG_ADMIN[@]}" -tAc "SELECT 1 FROM pg_roles WHERE rolname='vesper'" | grep -q 1; then
    "${PG_ADMIN[@]}" -c "CREATE USER vesper WITH PASSWORD '${PG_PASSWORD}';"
    echo "stage: postgres — created role vesper"
  else
    echo "stage: postgres — role vesper exists"
  fi
  if ! "${PG_ADMIN[@]}" -tAc "SELECT 1 FROM pg_database WHERE datname='vesper'" | grep -q 1; then
    "${PG_ADMIN[@]}" -c "CREATE DATABASE vesper OWNER vesper;"
    echo "stage: postgres — created database vesper"
  else
    echo "stage: postgres — database vesper exists"
  fi
  "${PG_ADMIN[@]}" -c "ALTER DATABASE vesper OWNER TO vesper;" >/dev/null
  DSN="postgres://vesper:${PG_PASSWORD}@127.0.0.1:5432/vesper?sslmode=disable"
else
  DSN="$PG_DSN"
fi

# --- stage: admin credential -------------------------------------------------------
# Resolution order: flag > existing central.env > generated (persisted 0600).
CREDS_FILE=/root/.vesper-admin-creds
if [[ -z "$ADMIN_PASSWORD" && -f "$ETC_DIR/central.env" ]]; then
  ADMIN_PASSWORD="$(sed -n 's/^VESPER_ADMIN_PASSWORD=//p' "$ETC_DIR/central.env" | head -1)"
  echo "stage: admin — recovered password from existing central.env"
fi
if [[ -z "$ADMIN_PASSWORD" && -f "$CREDS_FILE" ]]; then
  ADMIN_PASSWORD="$(sed -n 's/^VESPER_ADMIN_PASSWORD=//p' "$CREDS_FILE" | head -1)"
  echo "stage: admin — recovered password from $CREDS_FILE"
fi
GENERATED=0
if [[ -z "$ADMIN_PASSWORD" ]]; then
  ADMIN_PASSWORD="$(openssl rand -hex 12)"
  GENERATED=1
  echo "stage: admin — generated password (see $CREDS_FILE)"
fi

# --- stage: central.env (preserved unless --reconfigure) -----------------------------
ENV_FILE="$ETC_DIR/central.env"
if [[ -f "$ENV_FILE" && $RECONFIGURE_ENV -eq 0 ]]; then
  echo "stage: env — kept existing $ENV_FILE (use --reconfigure-central-env to rewrite)"
else
  cat > "$ENV_FILE" <<EOF
VESPER_PG_DSN=${DSN}
VESPER_REST_ADDR=:8080
VESPER_GRPC_ADDR=${GRPC_ADDR}
VESPER_GRPC_PUBLIC_SAN=${PUBLIC_SAN}
VESPER_PKI_DIR=${CENTRAL_DIR}/pki
VESPER_MASTER_KEY_FILE=${MASTER_KEY_FILE}
VESPER_ADMIN_NAME=${ADMIN_NAME}
VESPER_ADMIN_PASSWORD=${ADMIN_PASSWORD}
VESPER_LOG_LEVEL=info
EOF
  chown root:vesper "$ENV_FILE"
  chmod 0640 "$ENV_FILE"
  echo "stage: env — wrote $ENV_FILE (grpc ${GRPC_ADDR}, san '${PUBLIC_SAN}')"
fi

# --- stage: firewall (remote mode only) ---------------------------------------------------
if [[ $GRPC_PUBLIC -eq 1 ]] && command -v ufw >/dev/null 2>&1; then
  if ! ufw status 2>/dev/null | grep -q "^8443/tcp"; then
    ufw allow 8443/tcp comment 'vesper agent gRPC mTLS' >/dev/null
    echo "stage: firewall — ufw allow 8443/tcp (agent gRPC mTLS)"
  else
    echo "stage: firewall — ufw 8443/tcp already allowed"
  fi
fi

# --- stage: binary + unit -------------------------------------------------------------
install -m 0755 "$CENTRAL_BIN" /usr/local/bin/vesper-central
install -m 0644 "${HERE}/systemd/vesper-central.service" /etc/systemd/system/vesper-central.service
systemctl daemon-reload
systemctl enable vesper-central.service >/dev/null
systemctl restart vesper-central.service

# --- stage: health check -----------------------------------------------------------------
echo "stage: health — waiting for vesper-central"
for i in $(seq 1 30); do
  if curl -sf -m 2 http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
    echo "stage: health — healthz ok after ${i}s"
    break
  fi
  [[ $i -eq 30 ]] && { echo "stage: health — FAILED (journalctl -u vesper-central)" >&2; exit 1; }
  sleep 1
done
CODE="$(curl -s -o /dev/null -w '%{http_code}' -m 5 -X POST http://127.0.0.1:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d "{\"name\":\"${ADMIN_NAME}\",\"password\":\"${ADMIN_PASSWORD}\"}")"
if [[ "$CODE" == "200" ]]; then
  echo "stage: health — admin login ok (200)"
else
  echo "stage: health — login returned $CODE" >&2
  exit 1
fi

# --- stage: credential persistence ---------------------------------------------------------
if [[ $GENERATED -eq 1 ]]; then
  printf 'VESPER_ADMIN_NAME=%s\nVESPER_ADMIN_PASSWORD=%s\n' "$ADMIN_NAME" "$ADMIN_PASSWORD" > "$CREDS_FILE"
  chmod 0600 "$CREDS_FILE"
  echo "installed: central user=vesper data=$CENTRAL_DIR admin=${ADMIN_NAME}"
  echo "  admin password (also in $CREDS_FILE, 0600):"
  echo "    ${ADMIN_PASSWORD}"
else
  echo "installed: central user=vesper data=$CENTRAL_DIR admin=${ADMIN_NAME} (password from flags/env/creds)"
fi