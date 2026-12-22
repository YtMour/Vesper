#!/usr/bin/env bash
# check-versions.sh — CI version gate (ADR-0012 §4; TECH_STACK §7 baseline).
# Verifies: go toolchain presence, three-module go directive consistency,
# node/pnpm/buf availability. Exits non-zero only on directive mismatch.
set -uo pipefail
cd "$(dirname "$0")/.."
status=0

echo "== Go =="
go version || exit 1
echo "  baseline: Go 1.27+ (TECH_STACK §7); toolchain auto-managed via go.work"

echo "== module go directives =="
gos=""
for m in api/gen backend/central backend/agent; do
  d=$(grep -m1 '^go ' "$m/go.mod" | awk '{print $2}')
  echo "  $m: go $d"
  gos="$gos $d"
done
uniq=$(echo "$gos" | tr ' ' '\n' | sort -u | grep -c .)
if [ "$uniq" = "1" ]; then
  echo "  OK: all three modules share one go directive"
else
  echo "  MISMATCH: go directives differ (ADR-0012 §4)"
  status=1
fi

echo "== Node =="
node --version 2>/dev/null || echo "  node: MISSING (baseline: 22 LTS)"
pnpm --version 2>/dev/null || echo "  pnpm: MISSING"

echo "== buf =="
export PATH="$(go env GOPATH)/bin:$PATH"
buf --version 2>/dev/null || echo "  buf: MISSING (go install github.com/bufbuild/buf/cmd/buf)"

echo "== deps (major pins, TECH_STACK §7) =="
for dep in "google.golang.org/grpc" "google.golang.org/protobuf" "github.com/google/uuid" "modernc.org/sqlite"; do
  v=$(grep -h "	$dep " backend/*/go.mod api/gen/go.mod 2>/dev/null | awk '{print $2}' | sort -u | tr '\n' ' ')
  echo "  $dep: ${v:-not yet required}"
done

exit $status