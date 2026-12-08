#!/usr/bin/env bash
# Prints the third-party notices that a ramune binary built on Ekuma, the
# default backend (without -tags jsc), must ship with, taken from the Ekuma
# module that this checkout builds against.
#
# Usage: scripts/ekuma-notices.sh <goos> > THIRD_PARTY_NOTICES
#
# Every Ekuma build includes Unicode character and emoji data under the
# Unicode License v3, and Windows builds also include the CLDR Windows time
# zone mappings. The notices for Intl data apply only to builds that import
# github.com/hajimehoshi/ekuma/intl, which ramune does not; the script fails
# if that changes. See the License section of Ekuma's README.

set -euo pipefail

goos="${1:?usage: $0 <goos>}"

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

mod=github.com/hajimehoshi/ekuma
dir="$(go list -m -f '{{.Dir}}' "$mod")"
version="$(go list -m -f '{{.Version}}' "$mod")"
if [[ -z "$dir" ]]; then
  echo "ekuma-notices: $mod is not downloaded; run go mod download" >&2
  exit 1
fi

if GOOS="$goos" go list -deps ./cmd/ramune ./cmd/ramune-toolchain | grep -qx "$mod/intl"; then
  echo "ekuma-notices: $mod/intl is linked; add its notices (see Ekuma's README)" >&2
  exit 1
fi

section() {
  printf '==== %s ====\n\n' "$1"
  cat "$dir/$2"
  printf '\n'
}

printf 'This software includes Ekuma %s (https://%s).\n\n' "$version" "$mod"
section "Ekuma" LICENSE
section "Unicode character and emoji data in Ekuma" internal/unicode/LICENSE
if [[ "$goos" == windows ]]; then
  section "CLDR Windows time zone mappings in Ekuma" internal/datetime/NOTICE
fi
