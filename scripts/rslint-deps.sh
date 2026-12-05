#!/bin/bash
set -euo pipefail

# Print, as import paths of rslint's own module, every package ramune's lint
# code needs: the rslint packages cmd/ramune-toolchain imports and all they
# depend on, tests excluded. sync-rslint.sh copies the rslint and shim
# packages among them, sync-tsgo-pinned.sh the tsgo ones. Add a root when
# ramune starts importing another rslint package.
#
# Runs in third_party/rslint, whose go.work resolves the shims' tsgo module to
# its typescript-go submodule, so both submodules must be checked out.

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
RSLINT_SRC="$SCRIPT_DIR/../third_party/rslint"

ROOTS=(
    ./internal/config
    ./internal/config/discovery
    ./internal/config/lint
    ./internal/config/target
    ./internal/linter
    ./internal/linter/loader
    ./internal/program/loader
    ./internal/rule
    ./internal/rules
    ./internal/utils
    github.com/microsoft/TypeScript/tsc/shim/ast
    github.com/microsoft/TypeScript/tsc/shim/scanner
    github.com/microsoft/TypeScript/tsc/shim/tspath
    github.com/microsoft/TypeScript/tsc/shim/vfs
)

cd "$RSLINT_SRC"
go list -deps "${ROOTS[@]}"
