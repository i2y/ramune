#!/bin/bash
set -euo pipefail

# Sync rslint packages for ramune lint.
# Copies the rslint and shim packages ramune's lint code needs (listed by
# rslint-deps.sh) from third_party/rslint into internal/rslint/ with import
# paths rewritten, then merges the one-package-per-rule directories into
# their registry packages. Run sync-tsgo-pinned.sh first: the merge
# type-checks the tree, so tsgo_pinned/ must match.
# It also bundles the config API of rslint's npm package (defineConfig, the
# presets) into internal/rslint/configjs/ for reading rslint.config.ts. That
# step downloads the pinned `globals` package from the npm registry.

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
RSLINT_SRC="$ROOT_DIR/third_party/rslint"
DST="$ROOT_DIR/internal/rslint"

RSLINT_MODULE="github.com/web-infra-dev/rslint/internal"
SHIM_MODULE="github.com/microsoft/TypeScript/tsc/shim"
TSGO_MODULE="github.com/microsoft/TypeScript/tsc/internal"

echo "Syncing rslint packages..."
deps="$("$SCRIPT_DIR/rslint-deps.sh")"

# Clean everything rslint-managed. The sibling tsgo_pinned/ directory is
# managed by sync-tsgo-pinned.sh and must survive this sync.
mkdir -p "$DST"
for entry in "$DST"/*; do
    [ -e "$entry" ] || continue
    [ "$(basename "$entry")" = tsgo_pinned ] && continue
    rm -rf "$entry"
done

# Copy a package's non-test Go files and the files they embed. Rules embed
# their option schemas by name; any other kind of pattern is refused.
copy_pkg() {
    local src_dir="$1" dst_dir="$2" f line name
    mkdir -p "$dst_dir"
    for f in "$src_dir"/*.go; do
        [ -f "$f" ] || continue
        case "$f" in *_test.go) continue ;; esac
        cp "$f" "$dst_dir/"
    done
    while read -r line; do
        local names=()
        read -r -a names <<< "$line"
        for name in ${names[@]+"${names[@]}"}; do
            case "$name" in
                */*|*'*'*|*'?'*|*'['*|*'"'*|*'`'*)
                    echo "ERROR: $src_dir: unsupported //go:embed pattern $name" >&2
                    exit 1 ;;
            esac
            if [ ! -f "$src_dir/$name" ]; then
                echo "ERROR: $src_dir: embedded file $name not found" >&2
                exit 1
            fi
            cp "$src_dir/$name" "$dst_dir/"
        done
    done < <(sed -n 's|^[[:space:]]*//go:embed[[:space:]]||p' "$dst_dir"/*.go)
}

while read -r pkg; do
    copy_pkg "$RSLINT_SRC/internal/$pkg" "$DST/$pkg"
done < <(printf '%s\n' "$deps" | sed -n "s|^$RSLINT_MODULE/||p")
while read -r pkg; do
    copy_pkg "$RSLINT_SRC/shim/$pkg" "$DST/shim/$pkg"
done < <(printf '%s\n' "$deps" | sed -n "s|^$SHIM_MODULE/||p")

# --- Rewrite import paths ---
# 1. rslint internal -> github.com/i2y/ramune/internal/rslint/
# 2. tsgo shims      -> github.com/i2y/ramune/internal/rslint/shim/
# 3. tsgo internal (in shims) -> github.com/i2y/ramune/internal/rslint/tsgo_pinned/
#    (rslint shim linknames must match the exact tsgo commit rslint pins; that
#     version is synced separately into tsgo_pinned/ by sync-tsgo-pinned.sh.
#     The main internal/tsgo/ tracks upstream tsgo independently and is used
#     only by ramune's own code, not by the shim.)
find "$DST" -path "$DST/tsgo_pinned" -prune -o -name '*.go' -exec sed -i '' \
    -e "s|\"$RSLINT_MODULE/|\"github.com/i2y/ramune/internal/rslint/|g" \
    -e "s|\"$SHIM_MODULE/|\"github.com/i2y/ramune/internal/rslint/shim/|g" \
    -e "s|\"$TSGO_MODULE/|\"github.com/i2y/ramune/internal/rslint/tsgo_pinned/|g" \
    {} +

# --- Rewrite go:linkname targets in shim packages ---
find "$DST/shim" -name '*.go' -exec sed -i '' \
    "s|$TSGO_MODULE/|github.com/i2y/ramune/internal/rslint/tsgo_pinned/|g" \
    {} +

# Copy LICENSE
cp "$RSLINT_SRC/LICENSE" "$DST/LICENSE"

# --- Bundle the config API that rslint.config.ts imports from @rslint/core ---
# Before the merge: go mod tidy needs every package ramune imports to exist.
(cd "$ROOT_DIR" && go run ./scripts/rslintconfigjs -rslint third_party/rslint -out internal/rslint/configjs)

# --- Merge rule packages into their registries ---
# Every Go package that refers to tsgo's AST types compiles its own ~43 MB of
# generic instantiations, so one package per rule (~900 of them) would cost
# ~40 GB of build cache. scripts/mergerules folds each registry's rules into
# one package. It type-checks the tree, so go.mod must be tidy first.
#
# internal/rslint/rules is the catalog of every rule and imports the plugin
# registries, while typescript rules import core rules, so the core rules get
# a package of their own. The test_framework rules are shared by the jest and
# rstest plugins.
(cd "$ROOT_DIR" && go mod tidy)
groups=(
    "internal/rslint/rules/core=internal/rslint/rules"
    "internal/rslint/utils/test_framework/rules=internal/rslint/utils/test_framework/rules"
)
for rules_dir in "$DST/plugins"/*/rules; do
    [ -d "$rules_dir" ] || continue
    plugin="$(basename "$(dirname "$rules_dir")")"
    groups+=("internal/rslint/plugins/$plugin=internal/rslint/plugins/$plugin/rules")
done
(cd "$ROOT_DIR" && go run ./scripts/mergerules "${groups[@]}")

echo "Synced $(find "$DST" -path "$DST/tsgo_pinned" -prune -o -name '*.go' -print | wc -l | tr -d ' ') Go files to $DST"
