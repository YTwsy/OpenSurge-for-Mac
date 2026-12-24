#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d "${TMPDIR:-/private/tmp}/opensurge-repair-tests.XXXXXXXX")"
trap 'rm -rf "$work"' EXIT
cache="${CLANG_MODULE_CACHE_PATH:-$ROOT/bin/swift-cache}"
xcrun swiftc -module-cache-path "$cache" "$ROOT/apps/repair/Diagnosis.swift" "$ROOT/tests/packaging/RepairTests.swift" -o "$work/tests"
"$work/tests" "$@"
