#!/usr/bin/env bash
# Runs every frontend guard test: the tests that read the whole import graph,
# the source tree, the build config or an inventory of the app, and so live in
# folders a change rarely touches. A vitest run scoped to the folders a change
# touched skips them, and CI is then the first to fail.
#
# The list is found, not kept. A test file is a guard test when either
#  - its name contains "guard", "inventory" or ".lint." (any case), or
#  - its source calls readdirSync, which is how the tree-walking guards (the
#    import boundary, the text-size floor, the auth gate ownership) read the
#    source; a few ordinary tests that read a folder come along, and they are
#    cheap.
# Name a new guard test that way, or let it walk the tree, and this script
# runs it.
#
# Heavy (vitest over many files). On a shared machine run it under the lock,
# never nested inside another locked command:
#   lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 bash frontend/scripts/guard-tests.sh
set -euo pipefail

cd "$(dirname "$0")/.."

guards=()
while IFS= read -r -d '' file; do
  name="$(basename "$file" | tr '[:upper:]' '[:lower:]')"
  case "$name" in
    *guard* | *inventory* | *.lint.*) guards+=("${file#./}") ;;
    *) if grep -q 'readdirSync' "$file"; then guards+=("${file#./}"); fi ;;
  esac
done < <(find . \( -name node_modules -o -name .next \) -prune -o -type f \
  \( -name '*.test.ts' -o -name '*.test.tsx' \) -print0 | sort -z)

if [ "${#guards[@]}" -eq 0 ]; then
  echo "guard-tests: found no guard tests; the rule above no longer matches anything" >&2
  exit 1
fi

echo "guard-tests: ${#guards[@]} file(s):"
printf '  %s\n' "${guards[@]}"
exec bun run test:run "${guards[@]}"
