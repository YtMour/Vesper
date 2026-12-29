#!/usr/bin/env bash
# lint-no-shell.sh — T3.7 CI gate: no shell execution lane in agent code.
#
# M2.1/M2.2 rule: every command that touches the host goes through the
# execx argv lane (docker CLI, compose CLI). A shell (`sh -c`, `bash -c`,
# `exec.Command` with a shell binary) in non-test agent code is a review
# flag, never an accident — the argv lane exists precisely so there is no
# quoting surface.
#
# Escape hatch: a `// no-shell:allow` comment on the line above.
#
# Usage: scripts/lint-no-shell.sh   (exit 0 clean, 1 violations, 2 usage)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
AGENT="$ROOT/backend/agent"

if [[ ! -d "$AGENT" ]]; then
  echo "lint-no-shell: $AGENT not found" >&2
  exit 2
fi

# Shell binaries as the program name:
#   exec.Command("sh"|"/bin/sh"|…, …)  /  exec.CommandContext(…)
#   "sh", "-c" argv pairs anywhere (catches argv-lane smuggling)
SHELLS='(sh|bash|zsh|dash|ksh|csh|fish)'
PATTERN="\bexec\.Command(Context)?\(\s*(\"(/usr)?/bin/)?${SHELLS}\"|(\"(sh|bash|zsh|dash|ksh|csh|fish)\"[[:space:]]*,[[:space:]]*\"-c\"|[\"/usr]?/bin/${SHELLS}[[:space:]]*\"[[:space:]]*,[[:space:]]*\"-c\"|(^|[^A-Za-z_\"])${SHELLS}[[:space:]]*,[[:space:]]*\"-c\")"

violations=0
while IFS= read -r hit; do
  file="${hit%%:*}"
  rest="${hit#*:}"
  line="${rest%%:*}"
  [[ "$file" == *_test.go ]] && continue
  body="$(sed -n "${line}p" "$file")"
  trimmed="${body#"${body%%[![:space:]]*}"}"
  # Comments and doc strings are noise, not lanes.
  [[ "$trimmed" == //* || "$trimmed" == \#* || "$trimmed" == \** ]] && continue
  prev="$(sed -n "$((line > 1 ? line - 1 : 1))p" "$file")"
  [[ "$prev" == *"no-shell:allow"* ]] && continue
  echo "shell lane: ${file#"$ROOT/"}:${line}: $(echo "$body" | sed 's/^[[:space:]]*//')"
  violations=$((violations + 1))
done < <(grep -rnE "$PATTERN" "$AGENT/internal" "$AGENT/cmd" 2>/dev/null || true)

if (( violations > 0 )); then
  echo "" >&2
  echo "lint-no-shell: $violations violation(s) — route host commands through the execx argv lane (AGENTS.md §3). Escape hatch: // no-shell:allow." >&2
  exit 1
fi

echo "lint-no-shell: clean ($(find "$AGENT" -name '*.go' -not -name '*_test.go' | wc -l) files scanned)"