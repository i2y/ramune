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
# collation, calendar and word break data, whose notices follow, and link
# purego on macOS. See docs/distribution.md of Ekuma.
#
# A notice that a new version of Ekuma drops or adds is an error, which CI
# finds.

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
# Ramune's own code links purego too, on more systems than Ekuma's.
purego=false
if grep -qx "github.com/ebitengine/purego" <<<"$deps"; then
  purego=true
fi

known="internal/datetime/NOTICE
internal/intl/calendar/NOTICE
internal/intl/calendar/NOTICE-dotnet
internal/intl/calendar/NOTICE-lunarsolar
internal/intl/locale/NOTICE-purego
internal/unicode/cldr/NOTICE
internal/unicode/collation/NOTICE
internal/unicode/wordbreak/NOTICE-burmese
internal/unicode/wordbreak/NOTICE-cj
internal/unicode/wordbreak/NOTICE-khmer
internal/unicode/wordbreak/NOTICE-thai"
found="$(cd "$dir" && find . -type f -name 'NOTICE*' | sed 's|^\./||' | LC_ALL=C sort)"
if [[ "$found" != "$known" ]]; then
  echo "ekuma-notices: the notices in Ekuma $version are not the ones this script knows; see its docs/distribution.md:" >&2
  diff <(echo "$known") <(echo "$found") >&2 || true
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
if [[ "$intl" == true ]]; then
  section "CLDR locale data in Ekuma's intl" internal/unicode/cldr/NOTICE
  section "CLDR collation data in Ekuma's intl" internal/unicode/collation/NOTICE
  section "ICU calendar data in Ekuma's intl" internal/intl/calendar/NOTICE
  section "Historical Chinese calendar data from Lunar-Solar-Calendar-Converter in Ekuma's intl (MIT License)" internal/intl/calendar/NOTICE-lunarsolar
  section "Historical Korean calendar data from .NET in Ekuma's intl (MIT License)" internal/intl/calendar/NOTICE-dotnet
  section "ICU4C Thai word break dictionary in Ekuma's intl" internal/unicode/wordbreak/NOTICE-thai
  section "ICU4C Khmer word break dictionary in Ekuma's intl" internal/unicode/wordbreak/NOTICE-khmer
  section "ICU4C Burmese word break dictionary in Ekuma's intl" internal/unicode/wordbreak/NOTICE-burmese
  section "ICU4C Chinese and Japanese word break dictionary in Ekuma's intl" internal/unicode/wordbreak/NOTICE-cj
fi
if [[ "$purego" == true ]]; then
  section "purego (Apache License 2.0)" internal/intl/locale/NOTICE-purego
fi
