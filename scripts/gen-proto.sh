#!/usr/bin/env bash
# gen-proto.sh — regenerate api/gen from api/proto (ADR-0008: proto is the
# single contract source; api/gen is never hand-edited).
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="$(go env GOPATH)/bin:$PATH"

echo "== buf lint =="
(cd api/proto && buf lint)

echo "== buf generate =="
(cd api/proto && buf generate)

echo "== done -> api/gen/vesper/v1 =="
ls api/gen/vesper/v1/*.go | sed 's|.*/||'