#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ARGORA_BIN="${ARGORA_BIN:-}"
KEEP_TMP="${KEEP_TMP:-0}"
SMOKE_TMPDIR="${ARGORA_SMOKE_TMPDIR:-${TMPDIR:-/tmp}}"

if [ -n "$ARGORA_BIN" ]; then
  ARGORA_BIN="$(cd "$(dirname "$ARGORA_BIN")" && pwd)/$(basename "$ARGORA_BIN")"
fi

TMP_ROOT="$(mktemp -d "$SMOKE_TMPDIR/argora-release-smoke.XXXXXX")"
REPO="$TMP_ROOT/repo"
HOME_DIR="$TMP_ROOT/home"
FAKE_BIN="$TMP_ROOT/fake-bin"
BUILD_BIN="$TMP_ROOT/build-bin"

cleanup() {
  status=$?
  case "$TMP_ROOT" in
    "$SMOKE_TMPDIR"/argora-release-smoke.*) ;;
    *)
      echo "refusing to remove unexpected smoke temp root: $TMP_ROOT" >&2
      exit 1
      ;;
  esac
  if [ "$status" -eq 0 ] && [ "$KEEP_TMP" != "1" ]; then
    rm -rf "$TMP_ROOT"
  else
    echo "smoke temp root: $TMP_ROOT" >&2
  fi
}
trap cleanup EXIT

require_tool() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "missing required tool: $1" >&2
    echo "Install it in the Linux/WSL environment running this script, or pass ARGORA_BIN to an existing Linux-compatible Argora binary." >&2
    exit 127
  fi
}

require_tool git
require_tool find
require_tool grep

if [ -z "$ARGORA_BIN" ]; then
  require_tool go
  mkdir -p "$BUILD_BIN"
  ARGORA_BIN="$BUILD_BIN/argora"
  if [ "$(go env GOOS)" = "windows" ]; then
    ARGORA_BIN="$ARGORA_BIN.exe"
  fi
  echo "==> building Argora smoke binary: $ARGORA_BIN"
  (cd "$ROOT_DIR" && go build -o "$ARGORA_BIN" ./cmd/argora)
fi

if [ ! -x "$ARGORA_BIN" ]; then
  echo "Argora binary is not executable: $ARGORA_BIN" >&2
  exit 1
fi

mkdir -p "$REPO" "$HOME_DIR" "$FAKE_BIN"

cat > "$FAKE_BIN/codex" <<'FAKE_CODEX'
#!/usr/bin/env bash
set -euo pipefail

out=""
repo=""
mode=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --output-last-message)
      out="$2"
      shift 2
      ;;
    --cd)
      repo="$2"
      shift 2
      ;;
    --model)
      mode="$2"
      shift 2
      ;;
    *)
      shift
      ;;
  esac
done

if [ -z "$out" ]; then
  echo "fake codex missing --output-last-message" >&2
  exit 3
fi

mkdir -p "$(dirname "$out")"
base="$(basename "$out")"
slash_out="${out//\\//}"

if [ "$base" = "task-graph.json" ]; then
  run_id="$(basename "$(dirname "$out")")"
  cat > "$out" <<JSON
{
  "run_id": "$run_id",
  "tasks": [
    {
      "id": "task-001",
      "title": "Add run support",
      "description": "Implement a small deterministic smoke task.",
      "assigned_agent": "backend-engineer",
      "dependencies": [],
      "allowed_files": ["internal/run/**"],
      "forbidden_files": ["src/auth/**"],
      "acceptance_criteria": ["Task is represented"],
      "validation_commands": ["test -f internal/run/task-001.txt && grep -qx 'changed by release smoke' internal/run/task-001.txt"],
      "risk_level": "medium"
    }
  ]
}
JSON
  exit 0
fi

if [[ "$base" == *-result.md ]]; then
  task_id="${base%-result.md}"
  mkdir -p "$repo/internal/run"
  printf 'changed by release smoke\n' > "$repo/internal/run/$task_id.txt"
  cat > "$out" <<'RESULT'
worker completed
{"memory_update_suggestions":[{"target":"project/testing.md","type":"add","reason":"Document deterministic release smoke","suggested_text":"Run scripts/release-smoke.sh before release candidates.","confidence":"high"}]}
RESULT
  exit 0
fi

if [[ "$base" == *-review.json ]]; then
  cat > "$out" <<'JSON'
{
  "verdict": "pass",
  "summary": "Implementation satisfies the deterministic smoke task.",
  "blocking_issues": [],
  "non_blocking_issues": [],
  "security_concerns": [],
  "test_concerns": [],
  "confidence": 0.9
}
JSON
  exit 0
fi

if [[ "$slash_out" == */proposals/* && "$base" == *.json ]]; then
  cat > "$out" <<'JSON'
{"verdict":"pass","summary":"Proposal is actionable.","risks":[],"revision_suggestions":[],"confidence":0.85}
JSON
  exit 0
fi

if [[ "$slash_out" == */prd/agent-output/* ]]; then
  cat > "$out" <<'PRD'
# PRD

## Problem Statement

Owners need a product contract before planning.

## Target Users

- Software owners

## Goals

- Make scope explicit.

## Functional Requirements

- Capture approved behavior.

## Non-Functional Requirements

- Keep artifacts durable.

## Acceptance Criteria

- The deterministic smoke reaches final-submit and final report.

## Risks

- Release checks may drift from the product workflow.

## Test Plan

- Run the standalone release smoke.

## Release Notes

- Local release confidence is available.

## Open Questions

- None.

## Implementation Readiness Recommendation

Ready for planning.
PRD
  exit 0
fi

cat > "$out" <<'PROPOSALS'
# Proposals

## Proposal A: Small plan

Implement one deterministic smoke task and prove the owner-gated lifecycle.

## Proposal B: Large plan

Defer broader workflow expansion until the smoke is green.
PROPOSALS
FAKE_CODEX
chmod +x "$FAKE_BIN/codex"

cat > "$HOME_DIR/config.toml" <<EOF_CONFIG
default_agent = "codex"
max_parallel_tasks = 2
default_task_timeout_minutes = 10
require_plan_approval = true
require_task_approval = true
require_review = true
require_tests = true

[paths]
projects_dir = "$HOME_DIR/projects"
worktrees_dir = "$HOME_DIR/worktrees"

[git]
branch_prefix = "argora"

[memory]
auto_apply = false

[agents.codex]
enabled = true
binary = "$FAKE_BIN/codex"
model = ""

[agents.custom]
enabled = false
command = ""
EOF_CONFIG

export ARGORA_HOME="$HOME_DIR"
export PATH="$FAKE_BIN:$PATH"

echo "==> creating temporary git repo"
(cd "$REPO" && git init >/dev/null)
(cd "$REPO" && git config user.email smoke@example.local)
(cd "$REPO" && git config user.name "Argora Smoke")
mkdir -p "$REPO/internal/run"
printf '# Smoke Repo\n' > "$REPO/README.md"
printf 'base\n' > "$REPO/internal/run/base.txt"
(cd "$REPO" && git add . && git commit -m "chore: initial smoke commit" >/dev/null)

run_argora() {
  (cd "$REPO" && "$ARGORA_BIN" "$@")
}

echo "==> running owner-gated workflow"
run_argora init --project-id smoke --name "Smoke Project" >/dev/null
run_argora propose --skip-intake "add deterministic release smoke" >/dev/null
RUN_ID="$(find "$REPO/.argora/runs" -mindepth 1 -maxdepth 1 -type d -exec basename {} \; | sort | tail -n 1)"
if [ -z "$RUN_ID" ]; then
  echo "failed to find run id" >&2
  exit 1
fi
RUN_DIR="$REPO/.argora/runs/$RUN_ID"

run_argora approve "$RUN_ID" --proposal A >/dev/null
run_argora prd generate "$RUN_ID" >/dev/null
run_argora prd approve "$RUN_ID" >/dev/null
run_argora plan "$RUN_ID" >/dev/null
run_argora approve-tasks "$RUN_ID" >/dev/null
run_argora run "$RUN_ID" >/dev/null
run_argora integrate "$RUN_ID" >/dev/null

echo "==> verifying submit gate"
if run_argora submit "$RUN_ID" >"$TMP_ROOT/submit-before-decision.out" 2>"$TMP_ROOT/submit-before-decision.err"; then
  echo "submit unexpectedly succeeded before final-submit decision" >&2
  exit 1
fi
if ! grep -q 'final-submit decision' "$TMP_ROOT/submit-before-decision.err"; then
  echo "submit failed for an unexpected reason before final-submit decision" >&2
  cat "$TMP_ROOT/submit-before-decision.err" >&2
  exit 1
fi

run_argora decisions resolve "$RUN_ID" final-submit --choice submit >/dev/null
run_argora submit "$RUN_ID" >/dev/null
run_argora report "$RUN_ID" >/dev/null

echo "==> checking durable evidence"
test -f "$RUN_DIR/events.ndjson"
test -f "$RUN_DIR/integration-report.md"
test -f "$RUN_DIR/final-report.md"
test -f "$RUN_DIR/decisions/final-submit.json"
test -f "$REPO/.argora/memory/pending-updates.json"
test -n "$(find "$RUN_DIR/agent-logs" -type f -name '*.json' -print -quit)"
test -f "$RUN_DIR/tests/task-001-test.json"
test -f "$RUN_DIR/reviews/task-001-review.json"
test -f "$RUN_DIR/attempts/task-001/001/validation.json"
grep -q 'Readiness: ready' "$RUN_DIR/integration-report.md"
grep -q 'Final Report' "$RUN_DIR/final-report.md"
grep -q 'memory_update_suggestions' "$RUN_DIR/results/task-001-result.md"
grep -q 'mem-001' "$REPO/.argora/memory/pending-updates.json"
grep -q '"status": "pass"' "$RUN_DIR/tests/task-001-test.json"
grep -q '"verdict": "pass"' "$RUN_DIR/reviews/task-001-review.json"
grep -q '"resolved_choice": "submit"' "$RUN_DIR/decisions/final-submit.json"
grep -q '"type":"submit_finished"' "$RUN_DIR/events.ndjson"
test -f "$REPO/internal/run/task-001.txt"
test -z "$(cd "$REPO" && git status --porcelain)"

echo "release smoke passed"
echo "run_id: $RUN_ID"
echo "events: $RUN_DIR/events.ndjson"
echo "agent_logs: $RUN_DIR/agent-logs"
echo "integration_report: $RUN_DIR/integration-report.md"
echo "final_report: $RUN_DIR/final-report.md"
echo "memory_pending: $REPO/.argora/memory/pending-updates.json"
