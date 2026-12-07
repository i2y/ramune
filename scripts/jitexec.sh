#!/usr/bin/env bash
# The go test -exec program of the Makefile's TESTEXEC (macOS): signs the test
# binary with the ramune command's entitlements (entitlements.plist), which
# give a process JavaScriptCore's JIT, then runs it with its arguments.
set -euo pipefail
entitlements="$(cd "$(dirname "$0")/.." && pwd)/entitlements.plist"
if ! out=$(codesign --force --sign - --entitlements "$entitlements" "$1" 2>&1); then
	printf '%s\n' "$out" >&2
	exit 1
fi
exec "$@"
