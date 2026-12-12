#!/usr/bin/env bash
# Runs every frontend guard test: the tests that read the whole import graph,
# the build config or an inventory of the app, and so live in folders a
# change rarely touches. A vitest run scoped to the folders a change touched
# skips them, and CI is then the first to fail.
#
# The list is found, not kept: a guard test is a *.test.ts(x) file whose name
# contains "guard" or "inventory" (any case). Name a new guard test that way
# and this script runs it.
#
# Heavy (vitest over several files). On a shared machine run it under the
# lock, never nested inside another locked command:
#   lockf -k /Users/mtrifilo/.claude/psy-heavy.lock nice -n 15 bash frontend/scripts/guard-tests.sh
set -euo pipefail

cd "$(dirname "$0")/.."

guards=()
while IFS= read -r -d '' file; do
  guards+=("${file#./}")
done < <(find . \( -name node_modules -o -name .next \) -prune -o -type f \
  \( -iname '*guard*.test.ts' -o -iname '*guard*.test.tsx' -o -iname '*inventory*.test.ts' -o -iname '*inventory*.test.tsx' \) \
  -print0 | sort -z)

if [ "${#guards[@]}" -eq 0 ]; then
  echo "guard-tests: found no guard tests; the naming rule above no longer matches anything" >&2
  exit 1
fi

echo "guard-tests: ${#guards[@]} file(s):"
printf '  %s\n' "${guards[@]}"
exec bun run test:run "${guards[@]}"
