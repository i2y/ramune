#!/usr/bin/env bash
# Builds the documentation into build/docs (English) and build/docs/ja
# (Japanese), then checks it with finish.py. It needs Zensical in .venv:
#
#   python3 -m venv website/.venv
#   website/.venv/bin/pip install --require-hashes -r website/requirements.txt
#   website/build.sh
#
# (ZENSICAL may name another zensical binary.) The Japanese pages share the
# English stylesheet and pictures: they are copied into ja/, where git ignores
# them. The workflow .github/workflows/pages.yml puts build/docs under the
# landing page of docs/ and publishes both.
set -eu
cd "$(dirname "$0")"
zensical="${ZENSICAL:-.venv/bin/zensical}"
mkdir -p ja/stylesheets ja/assets
cp en/stylesheets/extra.css ja/stylesheets/extra.css
cp en/assets/* ja/assets/
# The page cache is keyed on the Markdown, not on what renders it.
rm -rf .cache
export PYTHONDONTWRITEBYTECODE=1
"$zensical" build --clean --strict
"$zensical" build --clean --strict -f zensical.ja.toml
python3 finish.py
