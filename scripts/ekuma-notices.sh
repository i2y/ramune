#!/usr/bin/env bash
# Prints the third-party notices that a ramune binary built on Ekuma, the
# default backend (without -tags jsc), must ship with, taken from the Ekuma
# module that this checkout builds against.
#
# Usage: scripts/ekuma-notices.sh <goos> [build tags] > THIRD_PARTY_NOTICES
#
# Every Ekuma build includes Unicode character and emoji data under the
# Unicode License v3, and Windows builds also include the CLDR Windows time
# zone mappings. Builds that link github.com/hajimehoshi/ekuma/intl, as
# ramune does unless it is built with -tags nointl, also include its locale,
# collation, calendar and word break data, whose notices follow. See the
# License section of Ekuma's README.

set -euo pipefail

goos="${1:?usage: $0 <goos> [build tags]}"
tags="${2:-}"

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

mod=github.com/hajimehoshi/ekuma
dir="$(go list -m -f '{{.Dir}}' "$mod")"
version="$(go list -m -f '{{.Version}}' "$mod")"
if [[ -z "$dir" ]]; then
  echo "ekuma-notices: $mod is not downloaded; run go mod download" >&2
  exit 1
fi

# The list is read whole before grep looks at it: grep -q would stop reading
# at the first match, and go list, writing the rest, would then fail with
# SIGPIPE, which pipefail turns into "no intl". A go list that fails stops
# the script.
deps="$(GOOS="$goos" go list -deps -tags "$tags" ./cmd/ramune ./cmd/ramune-toolchain)"
intl=false
if grep -qx "$mod/intl" <<<"$deps"; then
  intl=true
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
if [[ "$intl" == true ]]; then
  section "CLDR locale data in Ekuma's intl" internal/unicode/cldr/NOTICE
  section "CLDR collation data in Ekuma's intl" internal/unicode/collation/NOTICE
  section "ICU calendar data in Ekuma's intl" internal/intl/calendar/NOTICE
  section "Projected Chinese calendar data from lunar-go in Ekuma's intl (MIT License)" internal/intl/calendar/NOTICE-lunar-go
  section "Historical Chinese calendar data from Lunar-Solar-Calendar-Converter in Ekuma's intl (MIT License)" internal/intl/calendar/NOTICE-lunarsolar
  section "Historical Korean calendar data from .NET in Ekuma's intl (MIT License)" internal/intl/calendar/NOTICE-dotnet
  section "ICU4C Thai word break dictionary in Ekuma's intl" internal/unicode/wordbreak/NOTICE-thai
  section "ICU4C Khmer word break dictionary in Ekuma's intl" internal/unicode/wordbreak/NOTICE-khmer
  section "ICU4C Burmese word break dictionary in Ekuma's intl" internal/unicode/wordbreak/NOTICE-burmese
  section "ICU4C Chinese and Japanese word break dictionary in Ekuma's intl" internal/unicode/wordbreak/NOTICE-cj
fi
