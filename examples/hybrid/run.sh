#!/bin/sh
# Build and run the hybrid-extraction bench on both JSC and Ekuma backends.
# Requires `ramune` (or `ramune-toolchain`) installed and on PATH.
set -e

cd "$(dirname "$0")"

TOOLCHAIN="${RAMUNE_TOOLCHAIN:-ramune-toolchain}"
if ! command -v "$TOOLCHAIN" >/dev/null 2>&1; then
  # Fall back to `go run` when the toolchain binary isn't installed.
  TOOLCHAIN="go run github.com/i2y/ramune/cmd/ramune-toolchain"
fi

echo "=== Building 4 binaries (JSC / Ekuma × JS-only / hybrid) ==="
echo "--- Picker report (for the JSC hybrid build; same for Ekuma) ---"
$TOOLCHAIN compile                          -o bench-js           app.ts
$TOOLCHAIN compile --hybrid --hybrid-report -o bench-hybrid       app.ts
$TOOLCHAIN compile --tags ekuma             -o bench-js-ekuma     app.ts
$TOOLCHAIN compile --tags ekuma --hybrid    -o bench-hybrid-ekuma app.ts
echo ""

echo "### JSC + JIT (default) ###"
echo "--- JS-only ---"
./bench-js
echo ""
echo "--- Hybrid ---"
./bench-hybrid
echo ""
echo "### Ekuma (pure-Go, no JIT) ###"
echo "--- JS-only ---"
./bench-js-ekuma
echo ""
echo "--- Hybrid ---"
./bench-hybrid-ekuma
