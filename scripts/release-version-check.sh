#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${VERSION:-}"
EXPECTED_COMMIT="${COMMIT:-release-version-check}"
EXPECTED_BUILD_TIME="${BUILD_TIME:-2000-01-01T00:00:00Z}"
KEEP_TMP="${KEEP_TMP:-0}"

for tool in go make git; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "missing required tool: $tool" >&2
    echo "Install it in the Linux/WSL environment running this script." >&2
    exit 127
  fi
done

if [ -z "$VERSION" ]; then
  echo "VERSION is required, for example VERSION=v0.1.1" >&2
  exit 2
fi

if ! printf '%s\n' "$VERSION" | grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; then
  echo "VERSION must be an exact v-prefixed stable semantic version: $VERSION" >&2
  exit 2
fi

TMP_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/argora-version-check.XXXXXX")"
cleanup() {
  status=$?
  case "$TMP_ROOT" in
    "${TMPDIR:-/tmp}"/argora-version-check.*) ;;
    *)
      echo "refusing to remove unexpected version-check temp root: $TMP_ROOT" >&2
      exit 1
      ;;
  esac
  if [ "$KEEP_TMP" = "1" ]; then
    echo "version-check temp root: $TMP_ROOT" >&2
  else
    rm -rf "$TMP_ROOT"
  fi
  return "$status"
}
trap cleanup EXIT

OUT="${OUT:-$TMP_ROOT/argora-version-check}"

if [ "$(go env GOOS)" = "windows" ] && [[ "$OUT" != *.exe ]]; then
  OUT="$OUT.exe"
fi

if [ -e "$OUT" ]; then
  echo "refusing to overwrite existing version-check output: $OUT" >&2
  exit 2
fi

mkdir -p "$(dirname "$OUT")"

echo "==> building with release metadata"
(cd "$ROOT_DIR" && make build VERSION="$VERSION" COMMIT="$EXPECTED_COMMIT" BUILD_TIME="$EXPECTED_BUILD_TIME" OUT_DIR="$(dirname "$OUT")" BIN="$(basename "${OUT%.exe}")")

echo "==> checking version output"
output="$("$OUT" version)"
printf '%s\n' "$output"

printf '%s\n' "$output" | grep -Fx "version: $VERSION" >/dev/null
printf '%s\n' "$output" | grep -Fx "commit: $EXPECTED_COMMIT" >/dev/null
printf '%s\n' "$output" | grep -Fx "build_time: $EXPECTED_BUILD_TIME" >/dev/null

echo "release metadata check passed"
