#!/usr/bin/env bash
# scripts/growth-read_test.sh
#
# Self-test for scripts/growth-read.sh. Builds a throwaway checkout holding
# the wrapper and both snapshot scripts (each snapshot script behind a shim
# that logs its arguments), with a bare "origin" carrying prod-* tags, and
# puts a stub date (pinned today), a stub gcloud and the shared stub curl
# (scripts/testdata/snapshot-stub/curl, answering every API from invented
# per-day data) first on PATH. The snapshot docs it reads are written by the
# real snapshot scripts, so a template change that the wrapper no longer
# reads fails here.
#
# Cases: the standard window on each weekday around the three-day boundary;
# an explicit window (partial weeks, the not-standard note); --since without
# --until; a full run that writes both snapshot docs with explicit dates and
# no --force; reuse of existing snapshot docs; refusal to overwrite the read
# (exit 3, its path on stdout); a refused snapshot doc (the read written, exit
# 4, but 0 when the refused doc is the previous window's);
# the weekly join (impression-weighted position, partial weeks, the ratio at,
# just under and just over the mark, days present in only one series, a week
# that is not complete left unmarked, the window mark); a previous window
# that is missing or has one doc missing; a previous window of frozen
# captures from earlier script versions; a traffic doc captured before the
# left-out-segments split; a snapshot script that fails; snapshot docs of an
# unrecognised shape (some refusal paths, not all); the incident feed
# (overlap rules, offsets, entries with no end, each entry's updates oldest
# first, no updates, a long update text cut, unreachable, an error status,
# garbled, malformed updates); and the promotes (in window, none in window,
# unreadable). And the weekly scorecard: every kind of cell from a totals doc
# the real accounts-snapshot.sh writes (a stub psql serves the invented
# tables), no totals doc, a stale one, one of another database, a missing
# weekly table, malformed cells, snapshot docs captured before the mobile and
# iOS series, a day the device breakdown lacks, and that the wrapper never
# runs the accounts script. Its visitor actions table: whole, partly recorded
# and unrecorded weeks, a doc without the table, a database without it, and a
# malformed one, which is refused without the accounts figures.
#
# Runs in CI (Migration Lint) and locally:
#   bash scripts/growth-read_test.sh
#
# Needs bash, git, jq and python3. It touches nothing outside its own
# mktemp -d and needs no network and no credential.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
STUB_DATA="$SCRIPT_DIR/testdata/snapshot-stub"
FIXTURES="$SCRIPT_DIR/testdata/growth-read"

TMP="$(mktemp -d)" || exit 1
[ -d "$TMP" ] || exit 1
trap 'rm -rf "$TMP"' EXIT

REAL_DATE="$(command -v date)" || { echo "date is required"; exit 1; }
export REAL_DATE

FAILURES=0
CASE=""

fail() {
  FAILURES=$((FAILURES + 1))
  echo "FAIL [$CASE]: $*"
}

# --- Stubs and the throwaway checkout ----------------------------------------

BIN="$TMP/bin"
mkdir -p "$BIN"
cp "$STUB_DATA/curl" "$BIN/curl"
cat >"$BIN/date" <<'STUB'
#!/usr/bin/env bash
if [ "$*" = "-u +%Y-%m-%d" ]; then echo "$STUB_TODAY"; exit 0; fi
if [ "$*" = "-u +%Y-%m-%dT%H:%M:%SZ" ]; then echo "${STUB_TODAY}T10:20:30Z"; exit 0; fi
exec "$REAL_DATE" "$@"
STUB
cat >"$BIN/gcloud" <<'STUB'
#!/usr/bin/env bash
case "$*" in
  "auth application-default print-access-token") echo stub-token ;;
  *) echo "stub gcloud: unexpected call: $*" >&2; exit 9 ;;
esac
STUB
# Answers each `\o <file>` of accounts-snapshot.sh with the table of that name.
cat >"$BIN/psql" <<'STUB'
#!/usr/bin/env bash
while read -r meta file; do
  [ "$meta" = '\o' ] && cp "$STUB_TABLES/$file" "./$file"
done
exit 0
STUB
chmod +x "$BIN/curl" "$BIN/date" "$BIN/gcloud" "$BIN/psql"
export PATH="$BIN:$PATH"
export STUB_LOG="$TMP/requests.log"
export SHIM_LOG="$TMP/snapshot-args.log"
export VERCEL_API_KEY="stub-key"
export STUB_STATUS="$FIXTURES/incidents.json"
export STUB_DAYS="$STUB_DATA/days.tsv"
export STUB_TODAY="2026-12-12"
export GIT_CONFIG_GLOBAL=/dev/null
export GIT_CONFIG_NOSYSTEM=1

REPO="$TMP/repo"
mkdir -p "$REPO/scripts/real"
cp "$SCRIPT_DIR/growth-read.sh" "$REPO/scripts/"
cp "$SCRIPT_DIR/gsc-snapshot.sh" "$SCRIPT_DIR/traffic-snapshot.sh" "$REPO/scripts/real/"
cp "$SCRIPT_DIR/accounts-snapshot.sh" "$REPO/scripts/real/"
for name in gsc-snapshot.sh traffic-snapshot.sh accounts-snapshot.sh; do
  cat >"$REPO/scripts/$name" <<SHIM
#!/usr/bin/env bash
echo "$name \$*" >>"\$SHIM_LOG"
if [ "\${SHIM_FAIL:-}" = "$name" ]; then echo "stub: $name failed" >&2; exit 1; fi
exec bash "\$(dirname "\$0")/real/$name" "\$@"
SHIM
done

g() { git -C "$REPO" -c user.name=t -c user.email=t@example.invalid "$@" >/dev/null 2>&1; }
g init -q
g commit -q --allow-empty -m one
g tag prod-2026-10-30.1
g tag -a -m "annotated" prod-2026-11-09.1
g commit -q --allow-empty -m two
g tag prod-2026-11-20.1
g tag prod-2026-11-20.2
g tag prod-2026-12-07.1
g tag prod-not-a-date
COMMIT_ONE="$(git -C "$REPO" rev-parse "prod-2026-11-09.1^{commit}")"
COMMIT_TWO="$(git -C "$REPO" rev-parse HEAD)"
git init -q --bare "$TMP/origin.git"
g remote add origin "$TMP/origin.git"
g push -q origin --tags
# A second remote holding only tags outside the standard window.
git init -q --bare "$TMP/quiet.git"
g push -q "$TMP/quiet.git" prod-2026-10-30.1 prod-2026-12-07.1

UNDER_TEST="$REPO/scripts/growth-read.sh"
SNAPSHOT_DIR="$REPO/scripts/real"

# --- Helpers -------------------------------------------------------------------

run() {
  # run <out-dir> [args...]: the wrapper, with --out first
  local out="$1"
  shift
  : >"$STUB_LOG"
  : >"$SHIM_LOG"
  OUTPUT="$(bash "$UNDER_TEST" --out "$out" "$@" 2>"$TMP/stderr")"
  STATUS=$?
  ERRORS="$(cat "$TMP/stderr")"
}

read_doc() { DOC="$1/growth-read-$2_$3.md"; }

snapshot() {
  # snapshot <out-dir> <since> <until>: both snapshot docs, from the real scripts
  bash "$SNAPSHOT_DIR/gsc-snapshot.sh" --since "$2" --until "$3" --out "$1" >/dev/null 2>&1 \
    || fail "could not write the gsc fixture doc for $2 → $3"
  bash "$SNAPSHOT_DIR/traffic-snapshot.sh" --since "$2" --until "$3" --out "$1" >/dev/null 2>&1 \
    || fail "could not write the traffic fixture doc for $2 → $3"
}

# standard_docs <out-dir>: a copy of the standard window's two snapshot docs
# over days.tsv, written once by the real scripts.
standard_docs() {
  if [ ! -d "$TMP/standard-docs" ]; then
    snapshot "$TMP/standard-docs" 2026-11-09 2026-12-06
  fi
  mkdir -p "$1"
  cp "$TMP/standard-docs"/*-snapshot-2026-11-09_2026-12-06.md "$1/"
}

# The weekly table's rows: one per kind of cell the scorecard words.
export STUB_TABLES="$TMP/tables"
mkdir -p "$STUB_TABLES"
tsv() { printf '%s\n' "$@" | tr '~' '\t'; }
WEEKLY_COLUMNS='week_start~sign_ups~weekly_active~active_28d~engaged_28d_at_least~engaged_28d_unknown~measured_7d~returned_7d~measured_30d~returned_30d~week_days~window_days'
tsv 'non_admin' '53' >"$STUB_TABLES/totals.tsv"
tsv 'record~state~first_day~last_day' 'active days~recorded~2026-11-10~2026-12-12' \
  'sign-up steps~recorded~2026-11-10~2026-12-12' \
  'visitor actions~recorded~2026-11-10~2026-12-12' >"$STUB_TABLES/recording.tsv"
tsv 'window_coverage' 'full' >"$STUB_TABLES/activity_now.tsv"
for name in created_per_month marks_per_month active_per_month admin_marks returned calendar_links notifications signup_steps; do
  tsv 'column' 'x' >"$STUB_TABLES/$name.tsv"
done
tsv "$WEEKLY_COLUMNS" \
  '2026-10-05~99~99~99~99~99~99~99~99~99~full~full' \
  '2026-10-12~3~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~none~none' \
  '2026-10-19~0~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~none~none' \
  '2026-10-26~4~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~none~none' \
  '2026-11-02~2~1~1~0~0~2~1~2~2~partial~partial' \
  '2026-11-09~5~6~7~3~2~5~2~4~3~full~partial' \
  '2026-11-16~6~6~8~4~1~6~1~too_new~too_new~full~full' \
  '2026-11-23~7~6~9~5~0~0~0~too_new~too_new~full~full' \
  '2026-11-30~8~6~0~0~0~too_new~too_new~too_new~too_new~full~full' >"$STUB_TABLES/weekly.tsv"

# The header is the real script's: its ACTION_COLUMNS, each with its signed-in part.
ACTIONS_HEADER="$(sed -n '/^ACTION_COLUMNS=(/,/)$/p' "$SCRIPT_DIR/accounts-snapshot.sh" | grep -o ':[a-z_]*' | tr -d ':' \
  | awk 'BEGIN { printf "week_start" } { printf "~%s~%s_signed_in", $1, $1 } END { print "~week_days" }')"
NO_ACTIONS='not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~not_recorded~none'
# Weeks 2026-10-12 and 2026-10-19 have no row.
tsv "$ACTIONS_HEADER" "2026-10-26~$NO_ACTIONS" "2026-11-02~$NO_ACTIONS" \
  '2026-11-09~4~1~0~0~2~0~1~1~9~3~partial' \
  '2026-11-16~0~0~21~2~5~5~3~0~40~4~full' \
  "2026-11-23~$NO_ACTIONS" \
  '2026-11-30~6~2~18~0~0~0~2~1~33~5~full' >"$STUB_TABLES/visitor_actions.tsv"

# accounts_doc <out-dir>: a totals doc from the real accounts script, dated
# STUB_TODAY. It is given an address that cannot exist, never --production; the
# Target line a production read writes is put in afterwards.
PRODUCTION_TARGET='- Target: production (Railway project `psychic-homily`, environment `production`, service `Postgres`, sslmode `require`)'
accounts_doc() {
  local doc
  doc="$(FIXTURE_URL="postgres://u:p@db.fixture.invalid/x" bash "$SNAPSHOT_DIR/accounts-snapshot.sh" \
    --database-url-env FIXTURE_URL --totals-only --out "$1" 2>"$TMP/accounts-stderr" | tail -n 1)"
  [ -s "$doc" ] || { fail "could not write the accounts fixture doc: $(cat "$TMP/accounts-stderr")"; return; }
  awk -v target="$PRODUCTION_TARGET" '/^- Target: /{print target; next} {print}' "$doc" >"$TMP/accounts-doc" && cat "$TMP/accounts-doc" >"$doc"
}

score_rows() { awk '/^## Weekly scorecard$/{on=1; next} /^##/{on=0} on && /^\| 20/' "$DOC"; }
action_rows() { awk '/^### What visitors did$/{on=1; next} /^##/{on=0} on && /^\| 20/' "$DOC"; }

expect_action_rows() {
  local got
  got="$(action_rows)"
  [ "$got" = "$1" ] || fail "visitor action rows differ:$(diff <(printf '%s\n' "$1") <(printf '%s\n' "$got"))"
}
ACTIONS_NOT_READ="| 2026-11-09 | not read | not read | not read | not read | not read |
| 2026-11-16 | not read | not read | not read | not read | not read |
| 2026-11-23 | not read | not read | not read | not read | not read |
| 2026-11-30 | not read | not read | not read | not read | not read |"

expect_score_rows() {
  local got
  got="$(score_rows)"
  [ "$got" = "$1" ] || fail "scorecard rows differ:$(diff <(printf '%s\n' "$1") <(printf '%s\n' "$got"))"
}

expect_status() {
  [ "$STATUS" -eq "$1" ] || fail "expected exit $1, got $STATUS; stderr: $ERRORS"
}

expect_line() {
  grep -Fxq -- "$1" "$DOC" 2>/dev/null || fail "expected the doc to contain the line: $1"
}

expect_no_text() {
  if grep -Fq -- "$1" "$DOC" 2>/dev/null; then fail "expected the doc not to contain: $1"; fi
}

expect_stderr() {
  printf '%s\n' "$ERRORS" | grep -Fq -- "$1" || fail "expected stderr to contain: $1; got: $ERRORS"
}

expect_shim_log() {
  local got
  got="$(cat "$SHIM_LOG")"
  [ "$got" = "$1" ] || fail "expected snapshot script calls:
$1
got:
$got"
}

week_rows() { awk '/^## Weekly series$/{on=1; next} /^## /{on=0} on' "$DOC" | grep -E '^\| [0-9]{4}-[0-9]{2}-[0-9]{2}( \([0-9] days\))? \| '; }

expect_week_rows() {
  local got
  got="$(week_rows)"
  [ "$got" = "$1" ] || fail "weekly rows differ:$(diff <(printf '%s\n' "$1") <(printf '%s\n' "$got"))"
}

# Week rows of the standard window over days.tsv, with a split in both windows.
CURRENT_ROWS="$(cat <<'ROWS'
| 2026-11-09 | this | 14 | 1300 | 1.08% | 4.5 | 28 | 21 | 7 | 3.0 | 2.00 | 1.50 |  |
| 2026-11-16 | this | 100 | 3500 | 2.86% | 8.0 | 158 | 151 | 7 | 21.6 | 1.00 | 1.51 | **above 1.5** |
| 2026-11-23 | this | 100 | 3500 | 2.86% | 8.0 | 156 | 149 | 7 | 21.3 | 1.00 | 1.49 |  |
| 2026-11-30 | this | 25 (5 of 7 days) | 1250 | 2.00% | 6.0 | 77 | 70 | 7 | 10.0 | 1.00 | 2.00 (over 5 days) | **above 1.5** |
ROWS
)"
PREVIOUS_ROWS="$(for monday in 2026-10-12 2026-10-19 2026-10-26 2026-11-02; do
  echo "| $monday | previous | 14 | 700 | 2.00% | 10.0 | 21 | 14 | 7 | 2.0 | 1.00 | 1.00 |  |"
done)"

# ---------------------------------------------------------------- cases

# The window rule. A read already on disk for the expected window makes the
# run stop right after it prints the window, so these cases call no API.
WINDOW_OUT="$TMP/window-rule"
mkdir -p "$WINDOW_OUT"
for pinned in \
  "2026-12-07 Monday 2026-11-02 2026-11-29" \
  "2026-12-08 Tuesday 2026-11-02 2026-11-29" \
  "2026-12-09 Wednesday 2026-11-09 2026-12-06" \
  "2026-12-10 Thursday 2026-11-09 2026-12-06" \
  "2026-12-12 Saturday 2026-11-09 2026-12-06" \
  "2026-12-13 Sunday 2026-11-09 2026-12-06" \
  "2026-12-14 Monday 2026-11-09 2026-12-06" \
  "2026-12-06 Sunday 2026-11-02 2026-11-29"; do
  read -r day weekday want_since want_until <<<"$pinned"
  CASE="standard window with today pinned to $weekday $day"
  touch "$WINDOW_OUT/growth-read-${want_since}_${want_until}.md"
  STUB_TODAY="$day" run "$WINDOW_OUT"
  expect_status 3
  [ "$OUTPUT" = "$WINDOW_OUT/growth-read-${want_since}_${want_until}.md" ] \
    || fail "expected stdout to name the existing read, got: $OUTPUT"
  expect_stderr "growth-read: window ${want_since} → ${want_until} (the standard window on ${day})"
  expect_stderr "already exists"
  [ -s "$STUB_LOG" ] && fail "expected no request, got: $(cat "$STUB_LOG")"
  [ -s "$SHIM_LOG" ] && fail "expected no snapshot run"
done

CASE="--since without --until is refused"
run "$TMP/lonely" --since 2026-11-09
expect_status 1
expect_stderr "--since and --until go together"

CASE="a full run writes both snapshot docs with explicit dates and never --force"
OUT="$TMP/full"
snapshot "$OUT" 2026-10-12 2026-11-08
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
[ "$OUTPUT" = "$DOC" ] || fail "expected the last stdout line to be the read's path, got: $OUTPUT"
expect_shim_log "gsc-snapshot.sh --since 2026-11-09 --until 2026-12-06 --out $OUT
traffic-snapshot.sh --since 2026-11-09 --until 2026-12-06 --out $OUT"
[ -e "$OUT/gsc-snapshot-2026-11-09_2026-12-06.md" ] || fail "the gsc snapshot doc was not written"
[ -e "$OUT/traffic-snapshot-2026-11-09_2026-12-06.md" ] || fail "the traffic snapshot doc was not written"
expect_stderr "growth-read: window 2026-11-09 → 2026-12-06 (the standard window on 2026-12-12)"
expect_line "**Window:** 2026-11-09 → 2026-12-06 (28 days, inclusive)."
expect_line "**Previous window:** 2026-10-12 → 2026-11-08 (the 28 days ending the day before this window)."
expect_no_text "not the standard window"
expect_week_rows "$PREVIOUS_ROWS
$CURRENT_ROWS"
expect_line "| Measure | 2026-10-12 → 2026-11-08 | 2026-11-09 → 2026-12-06 |"
expect_line "| Search Console clicks | 56 | 239 |"
expect_line "| Search Console impressions | 2800 | 9550 |"
expect_line "| CTR | 2% | 2.5% |"
expect_line "| Average position | 10 | 7.3 |"
expect_line "| Search Console days served | 28 of 28 | 26 of 28 |"
expect_line "| google.com-referred visitor-days, all segments | 84 | 419 |"
expect_line "| google.com-referred visitor-days, left-out segments removed (quote this one) | 56 | 391 |"
expect_line "| The left-out segments | 28 | 28 |"
expect_line "| Pages per visit, left-out segments removed | 1.00 | 1.05 |"
expect_line "| Left-out-removed visitor-days per click (days in both series) | 1.00 | 1.55 (over 26 days) |"
expect_line "| Ratio above 1.5 |  | **above 1.5** |"
expect_line "Filters, 2026-11-09 → 2026-12-06: all segments \`referrerHostname eq 'google.com'\`; left-out segments removed \`referrerHostname eq 'google.com' and osName ne 'GNU/Linux'\`."
# The whole incident section, blank lines included, so the two tables stay
# two: the entries in order of stated start, in UTC, then each one's updates oldest
# first (two at the same time in the feed's reverse order). Every feed string
# is in a code span so it cannot become a link, markup or a table cell, and a
# long one is cut in the updates table. Read with `read`, not inside $(...):
# bash 3.2 mis-parses an apostrophe in a heredoc inside a command substitution.
IFS= read -r -d '' expected_incidents <<'ROWS'
From `https://status.search.google.com/incidents.json`, read 2026-12-12; times are UTC.

An entry's first update can be a preannouncement, and Google can post an update days after the date it reports, so an entry's stated start need not be its release: once Google has posted them, the release and completion dates are in its updates, quoted from the feed and listed oldest first in the second table, as a date an update's text names or, where a release update's text names none, as that update's posting time; an entry whose updates hold only a preannouncement has posted no release yet.

| Incident | Stated start | Stated end |
| --- | --- | --- |
| `Ends on the first day` | 2026-11-01 08:00 | 2026-11-09 00:30 |
| `Preannounced, released, completed` | 2026-11-10 16:00 | 2026-11-30 09:00 |
| `Offset times convert to UTC` | 2026-11-15 12:00 | 2026-11-15 17:00 |
| `No end key, preannounced only` | 2026-11-20 15:00 | no end recorded |
| `Markup [stays](https://example.invalid/) 'inert' <b>here</b>` | 2026-11-21 00:00 | 2026-11-21 01:00 |
| `Null end, empty updates` | 2026-11-24 15:00 | no end recorded |
| `A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on.` | 2026-11-26 00:00 | 2026-11-27 00:00 |
| `Released with no date in its text` | 2026-12-01 16:00 | 2026-12-03 09:00 |
| `Starts on the last day \| with a pipe` | 2026-12-06 23:30 | 2026-12-09 10:00 |

| Incident | Update posted | Status | Text |
| --- | --- | --- | --- |
| `Ends on the first day` | 2026-11-01 08:10 | none given | `This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs past the cut. This update text runs pa` (cut; 662 characters in all; the full text is on the Search Status Dashboard) |
| `Preannounced, released, completed` | 2026-11-10 16:05 | `SERVICE_INFORMATION` | `Preannounced the invented update.` |
| `Preannounced, released, completed` | 2026-11-18 12:00 | `SERVICE_INFORMATION` | `Released the invented update on November 16, 2026.` |
| `Preannounced, released, completed` | 2026-11-30 09:00 | `AVAILABLE` | `The rollout was complete as of November 30, 2026.` |
| `Offset times convert to UTC` | 2026-11-15 16:30 | `SERVICE_INFORMATION` | `Listed second at the same time, so the older.` |
| `Offset times convert to UTC` | 2026-11-15 16:30 | `AVAILABLE` | `Times with an offset are listed in UTC; listed first at the same time, so the newer.` |
| `No end key, preannounced only` | 2026-11-20 15:01 | `SERVICE_INFORMATION` | `Preannounced the invented update, which changes how invented pages are ranked for invented questions. It applies to every invented location and language. This update is scheduled to be released in the coming weeks, and its rollout may take up to two weeks to complete once it starts.` |
| `Markup [stays](https://example.invalid/) 'inert' <b>here</b>` | 2026-11-21 00:20 | `SERVICE_DISRUPTION` | `A pipe \| a 'backtick' [a link](https://example.invalid/) <https://example.invalid/auto> <b>bold</b> and a second line, C:\ \| a path,   a C1 control,   a tag,   a lone surrogate` |
| `Null end, empty updates` |  |  | no updates are listed |
| `A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long e` (cut; 223 characters in all; the full text is on the Search Status Dashboard) | 2026-11-26 01:00 | status of an unknown type | `A status that is not a string.` |
| `A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long e` (cut; 223 characters in all; the full text is on the Search Status Dashboard) | 2026-11-26 02:00 | none given | `An empty status.` |
| `A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long entry name that runs on. A long e` (cut; 223 characters in all; the full text is on the Search Status Dashboard) | 2026-11-26 03:00 | `SERVICE_INFORMATION_SERVICE_INFORMATION_SERVICE_INFORMATION_SERVICE_INFORMATION_SERVICE_INFORMATION_SERVICE_INFORMATION_SERVICE_INFORMATION_SERVICE_INFORMATION_SERVICE_INFORMATION_SERVICE_INFORMATION_` (cut; 220 characters in all; the full text is on the Search Status Dashboard) | `A status past the cut.` |
| `Released with no date in its text` | 2026-12-01 16:02 | `SERVICE_INFORMATION` | `Released the invented update <https://example.invalid/>, which applies globally.` |
| `Released with no date in its text` | 2026-12-03 09:00 | `AVAILABLE` | `The rollout was complete as of December 3, 2026.` |
| `Starts on the last day \| with a pipe` |  |  | no updates are listed |
ROWS
expected_incidents="${expected_incidents%$'\n'}"
incident_section="$(awk '/^## Google Search Status/{on=1; next} /^## /{on=0} on' "$DOC")"
got_incidents="$(printf '%s\n' "$incident_section" | sed '1{/^$/d;}')"
[ "$got_incidents" = "$expected_incidents" ] \
  || fail "incident section differs:$(diff <(printf '%s\n' "$expected_incidents") <(printf '%s\n' "$got_incidents"))"
# Case-blind and on the section's prose too: an entry with no end must not read
# as an update still running, in any capitalisation. The fixture's own texts
# avoid the phrase so that only the script's words are tested.
if printf '%s\n' "$incident_section" | grep -iq 'not ended'; then
  fail "expected the incident section not to say 'not ended'"
fi
# The promotes dated inside the window; an annotated tag resolves to its commit.
expected_promotes="$(cat <<ROWS
| Tag | Date | Commit |
| --- | --- | --- |
| \`prod-2026-11-09.1\` | 2026-11-09 | \`${COMMIT_ONE:0:9}\` |
| \`prod-2026-11-20.1\` | 2026-11-20 | \`${COMMIT_TWO:0:9}\` |
| \`prod-2026-11-20.2\` | 2026-11-20 | \`${COMMIT_TWO:0:9}\` |
ROWS
)"
got_promotes="$(awk '/^## Production promotes/{on=1; next} /^## /{on=0} on && /^\|/' "$DOC")"
[ "$got_promotes" = "$expected_promotes" ] \
  || fail "promote rows differ:$(diff <(printf '%s\n' "$expected_promotes") <(printf '%s\n' "$got_promotes"))"
expect_line "1 prod-* tag(s) outside the prod-YYYY-MM-DD.N scheme were left out."

CASE="existing snapshot docs are reused, not rewritten"
gsc_sum="$(cksum <"$OUT/gsc-snapshot-2026-11-09_2026-12-06.md")"
traffic_sum="$(cksum <"$OUT/traffic-snapshot-2026-11-09_2026-12-06.md")"
rm "$DOC"
run "$OUT"
expect_status 0
expect_shim_log ""
expect_stderr "growth-read: reusing $OUT/gsc-snapshot-2026-11-09_2026-12-06.md"
expect_stderr "growth-read: reusing $OUT/traffic-snapshot-2026-11-09_2026-12-06.md"
[ "$(cksum <"$OUT/gsc-snapshot-2026-11-09_2026-12-06.md")" = "$gsc_sum" ] || fail "the gsc doc changed"
[ "$(cksum <"$OUT/traffic-snapshot-2026-11-09_2026-12-06.md")" = "$traffic_sum" ] || fail "the traffic doc changed"
grep -q '^VERCEL \|^GSC ' "$STUB_LOG" && fail "expected no snapshot API request"
expect_week_rows "$PREVIOUS_ROWS
$CURRENT_ROWS"

CASE="an existing read is not overwritten"
read_sum="$(cksum <"$DOC")"
run "$OUT"
expect_status 3
[ "$OUTPUT" = "$DOC" ] || fail "expected stdout to name the existing read, got: $OUTPUT"
expect_stderr "already exists"
[ "$(cksum <"$DOC")" = "$read_sum" ] || fail "the read changed"
expect_shim_log ""
[ -s "$STUB_LOG" ] && fail "expected no request, got: $(cat "$STUB_LOG")"

CASE="previous window missing"
OUT="$TMP/no-previous"
standard_docs "$OUT"
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_week_rows "$CURRENT_ROWS"
expect_line "| Measure | 2026-11-09 → 2026-12-06 |"
expect_line "Previous window: not compared, because \`gsc-snapshot-2026-10-12_2026-11-08.md\` and \`traffic-snapshot-2026-10-12_2026-11-08.md\` are not in the output directory. Read from \`gsc-snapshot-2026-11-09_2026-12-06.md\` and \`traffic-snapshot-2026-11-09_2026-12-06.md\`. To compare, run \`scripts/gsc-snapshot.sh\` and \`scripts/traffic-snapshot.sh\` with --since 2026-10-12 --until 2026-11-08 and the same --out, delete this read, and run the wrapper again."

CASE="previous window with one doc missing, its gsc doc a frozen capture"
# A capture written by an earlier run of gsc-snapshot.sh: the wrapper must keep
# reading the docs already on disk. Its 2026-10-14 is served with no
# impressions, so it carries the template's empty CTR and position cells.
cp "$FIXTURES/gsc-snapshot-2026-10-12_2026-11-08.md" "$OUT/"
rm "$DOC"
run "$OUT"
expect_status 0
expect_no_text "was found but not read"
expect_week_rows "| 2026-10-12 | previous | 12 | 600 | 2.00% | 10.0 | no doc | no doc | no doc | no doc | no doc | no doc |  |
$(for monday in 2026-10-19 2026-10-26 2026-11-02; do
  echo "| $monday | previous | 14 | 700 | 2.00% | 10.0 | no doc | no doc | no doc | no doc | no doc | no doc |  |"
done)
$CURRENT_ROWS"
expect_line "| Measure | 2026-11-09 → 2026-12-06 |"
expect_line "Previous window: not compared, because \`traffic-snapshot-2026-10-12_2026-11-08.md\` is not in the output directory. Read from \`gsc-snapshot-2026-11-09_2026-12-06.md\` and \`traffic-snapshot-2026-11-09_2026-12-06.md\`. To compare, run \`scripts/traffic-snapshot.sh\` with --since 2026-10-12 --until 2026-11-08 and the same --out, delete this read, and run the wrapper again."

CASE="a traffic doc captured before the split"
cp "$STUB_DATA/pre-split-traffic-snapshot-2026-10-12_2026-11-08.md" "$OUT/traffic-snapshot-2026-10-12_2026-11-08.md"
rm "$DOC"
run "$OUT"
expect_status 0
no_split="no split in this capture"
expect_week_rows "| 2026-10-12 | previous | 12 | 600 | 2.00% | 10.0 | 21 | $no_split | $no_split | $no_split | $no_split | $no_split |  |
$(for monday in 2026-10-19 2026-10-26 2026-11-02; do
  echo "| $monday | previous | 14 | 700 | 2.00% | 10.0 | 21 | $no_split | $no_split | $no_split | $no_split | $no_split |  |"
done)
$CURRENT_ROWS"
expect_line "| Search Console clicks | 54 | 239 |"
expect_line "| google.com-referred visitor-days, all segments | 84 | 419 |"
expect_line "| google.com-referred visitor-days, left-out segments removed (quote this one) | $no_split | 391 |"
expect_line "| Left-out-removed visitor-days per click (days in both series) | $no_split | 1.55 (over 26 days) |"
expect_line "Filters, 2026-10-12 → 2026-11-08: all segments \`referrerHostname eq 'google.com'\`; this capture predates the left-out-segments split."
expect_no_text "| 0 |"

CASE="a previous window captured by earlier versions of both scripts is read"
# Both previous docs are frozen captures: a template edit that the wrapper
# follows must not strand the docs already on disk.
OUT="$TMP/frozen-previous"
standard_docs "$OUT"
cp "$FIXTURES/gsc-snapshot-2026-10-12_2026-11-08.md" "$FIXTURES/traffic-snapshot-2026-10-12_2026-11-08.md" "$OUT/"
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_no_text "was found but not read"
expect_no_text "not compared"
expect_week_rows "| 2026-10-12 | previous | 12 | 600 | 2.00% | 10.0 | 21 | 14 | 7 | 2.0 | 1.00 | 1.17 |  |
$(for monday in 2026-10-19 2026-10-26 2026-11-02; do
  echo "| $monday | previous | 14 | 700 | 2.00% | 10.0 | 21 | 14 | 7 | 2.0 | 1.00 | 1.00 |  |"
done)
$CURRENT_ROWS"
expect_line "| google.com-referred visitor-days, left-out segments removed (quote this one) | 56 | 391 |"

CASE="a refused doc of the previous window warns and still exits 0"
OUT="$TMP/refused-previous"
standard_docs "$OUT"
cp "$FIXTURES/gsc-snapshot-2026-10-12_2026-11-08.md" "$FIXTURES/traffic-snapshot-2026-10-12_2026-11-08.md" "$OUT/"
printf '\n## Daily series\n' >>"$OUT/gsc-snapshot-2026-10-12_2026-11-08.md"
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
[ "$OUTPUT" = "$DOC" ] || fail "expected stdout to name the read written, got: $OUTPUT"
expect_stderr "WARNING: gsc-snapshot-2026-10-12_2026-11-08.md was not read: it does not have exactly one ## Daily series heading"

CASE="a snapshot script that fails stops the run before any read is written"
OUT="$TMP/snapshot-fails"
SHIM_FAIL=traffic-snapshot.sh run "$OUT"
expect_status 1
expect_stderr "stub: traffic-snapshot.sh failed"
expect_stderr "traffic-snapshot.sh failed; its message is above"
read_doc "$OUT" 2026-11-09 2026-12-06
[ -e "$DOC" ] && fail "expected no read after a failed snapshot"
grep -q '^STATUS ' "$STUB_LOG" && fail "expected no context source to be read after a failed snapshot"

CASE="a snapshot doc whose Window line does not match its filename is not read"
OUT="$TMP/window-mismatch"
standard_docs "$OUT"
python3 - "$OUT/traffic-snapshot-2026-11-09_2026-12-06.md" <<'PY'
import sys
path = sys.argv[1]
text = open(path).read()
old = "**Window:** 2026-11-09 → 2026-12-06"
assert text.count(old) == 1
open(path, "w").write(text.replace(old, "**Window:** 2026-11-10 → 2026-12-06"))
PY
run "$OUT"
expect_status 4
read_doc "$OUT" 2026-11-09 2026-12-06
[ "$OUTPUT" = "$DOC" ] || fail "expected stdout to name the read written, got: $OUTPUT"
[ -e "$DOC" ] || fail "expected the read to be written despite the refused doc"
expect_stderr "traffic-snapshot-2026-11-09_2026-12-06.md was not read: its Window line does not match its filename"

CASE="a snapshot doc of an unrecognised shape is not read"
OUT="$TMP/unrecognised"
standard_docs "$OUT"
printf '\n## Daily series\n' >>"$OUT/gsc-snapshot-2026-11-09_2026-12-06.md"
run "$OUT"
expect_status 4
read_doc "$OUT" 2026-11-09 2026-12-06
expect_stderr "WARNING: gsc-snapshot-2026-11-09_2026-12-06.md was not read: it does not have exactly one ## Daily series heading"
expect_line "**\`gsc-snapshot-2026-11-09_2026-12-06.md\` was found but not read (it does not have exactly one ## Daily series heading),** so its figures below say \"not read\"."
expect_line "| 2026-11-16 | this | not read | not read | not read | not read | 158 | 151 | 7 | 21.6 | 1.00 | not read |  |"
expect_line "| Search Console clicks | not read |"

CASE="a traffic doc whose left-out table does not sum to its headline is not read"
OUT="$TMP/unrecognised-traffic"
standard_docs "$OUT"
python3 - "$OUT/traffic-snapshot-2026-11-09_2026-12-06.md" <<'PY'
import sys
path = sys.argv[1]
text = open(path).read()
head, _, tail = text.partition("### Daily, left-out segments removed")
open(path, "w").write(head + "### Daily, left-out segments removed" + tail.replace("| 2026-11-09 | 3 | 6 |", "| 2026-11-09 | 4 | 6 |", 1))
PY
run "$OUT"
expect_status 4
read_doc "$OUT" 2026-11-09 2026-12-06
expect_line "| 2026-11-16 | this | 100 | 3500 | 2.86% | 8.0 | not read | not read | not read | not read | not read | not read |  |"
expect_line "| google.com-referred visitor-days, left-out segments removed (quote this one) | not read |"

CASE="an explicit window: partial weeks, not standard, not marked when short"
OUT="$TMP/explicit"
run "$OUT" --since 2026-11-12 --until 2026-12-02
expect_status 0
read_doc "$OUT" 2026-11-12 2026-12-02
expect_shim_log "gsc-snapshot.sh --since 2026-11-12 --until 2026-12-02 --out $OUT
traffic-snapshot.sh --since 2026-11-12 --until 2026-12-02 --out $OUT"
expect_stderr "growth-read: window 2026-11-12 → 2026-12-02 (NOT the standard window, which on 2026-12-12 is 2026-11-09 → 2026-12-06)"
expect_line "**This is not the standard window.** It was passed with --since and --until; the standard window on 2026-12-12 is 2026-11-09 → 2026-12-06. Compare it with other reads only with that in mind."
# The previous window is 28 days whatever this window's length.
expect_line "**Previous window:** 2026-10-15 → 2026-11-11 (the 28 days ending the day before this window)."
expect_week_rows "$(cat <<'ROWS'
| 2026-11-09 (4 days) | this | 8 | 800 | 1.00% | 4.0 | 16 | 12 | 4 | 3.0 | 2.00 | 1.50 |  |
| 2026-11-16 | this | 100 | 3500 | 2.86% | 8.0 | 158 | 151 | 7 | 21.6 | 1.00 | 1.51 | **above 1.5** |
| 2026-11-23 | this | 100 | 3500 | 2.86% | 8.0 | 156 | 149 | 7 | 21.3 | 1.00 | 1.49 |  |
| 2026-11-30 (3 days) | this | 15 | 750 | 2.00% | 6.0 | 33 | 30 | 3 | 10.0 | 1.00 | 2.00 |  |
ROWS
)"

CASE="the standard window passed explicitly is the standard window"
OUT="$TMP/explicit-standard"
standard_docs "$OUT"
run "$OUT" --since 2026-11-09 --until 2026-12-06
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_no_text "not the standard window"

CASE="days present in only one series, and a served day with no impressions"
OUT="$TMP/one-series"
# 2026-11-17 leaves the left-out-segments series; 2026-11-24 is served by
# Search Console with no clicks and no impressions, which its doc prints with
# empty CTR and position cells.
awk -F '\t' -v OFS='\t' '
  $1 == "2026-11-17" {$7 = "-"; $8 = "-"}
  $1 == "2026-11-24" {$2 = 0; $3 = 0; $4 = "0"}
  {print}' "$STUB_DATA/days.tsv" >"$TMP/days-gap.tsv"
STUB_DAYS="$TMP/days-gap.tsv" snapshot "$OUT" 2026-11-09 2026-12-06
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_line "| 2026-11-16 | this | 100 | 3500 | 2.86% | 8.0 | 158 | 130 (6 of 7 days) | 6 (6 of 7 days) | 21.7 | 1.00 | 1.51 (over 6 days) | **above 1.5** |"
no_value="$(printf '\342\200\224')"
grep -Fxq "| 2026-11-24 | 0 | 0 | $no_value | $no_value |" "$OUT/gsc-snapshot-2026-11-09_2026-12-06.md" \
  || fail "expected the gsc doc to print the served day with no impressions as empty cells"
expect_line "| 2026-11-23 | this | 86 | 3000 | 2.87% | 8.0 | 156 | 149 | 7 | 21.3 | 1.00 | 1.73 | **above 1.5** |"
# The headline's visitor cells follow the weekly rules, so the weeks add up.
expect_line "| google.com-referred visitor-days, left-out segments removed (quote this one) | 370 (27 of 28 days) |"
expect_line "| The left-out segments | 27 (27 of 28 days) |"

CASE="a complete week with visitors and no clicks is marked"
OUT="$TMP/no-clicks"
awk -F '\t' -v OFS='\t' '$1 >= "2026-11-16" && $1 <= "2026-11-22" {$2 = 0} {print}' "$STUB_DATA/days.tsv" >"$TMP/days-no-clicks.tsv"
STUB_DAYS="$TMP/days-no-clicks.tsv" run "$OUT" --since 2026-11-16 --until 2026-11-22
expect_status 0
read_doc "$OUT" 2026-11-16 2026-11-22
expect_week_rows "| 2026-11-16 | this | 0 | 3500 | 0.00% | 8.0 | 158 | 151 | 7 | 21.6 | 1.00 | no clicks | **above 1.5** |"
expect_line "| Ratio above 1.5 | **above 1.5** |"

CASE="the incident feed is unreachable"
OUT="$TMP/feed-down"
standard_docs "$OUT"
STUB_STATUS=down run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_line "**Unreadable:** \`https://status.search.google.com/incidents.json\` could not be read (\`the request failed (curl: (6) stub: could not resolve host)\`), so this section lists nothing. Read the Search Status Dashboard by hand."
expect_no_text "| Incident |"
expect_no_text "none of its"

CASE="the incident feed answers with something else"
rm "$DOC"
STUB_STATUS=garbled run "$OUT"
expect_status 0
expect_line "**Unreadable:** \`https://status.search.google.com/incidents.json\` could not be read (\`its body is not the incident list this script reads: ValueError: not a list\`), so this section lists nothing. Read the Search Status Dashboard by hand."

CASE="the incident feed answers with an error status"
rm "$DOC"
STUB_STATUS=http503 run "$OUT"
expect_status 0
expect_line "**Unreadable:** \`https://status.search.google.com/incidents.json\` could not be read (\`the feed answered HTTP 503\`), so this section lists nothing. Read the Search Status Dashboard by hand."
expect_no_text "none of its"

CASE="an incident time out of range makes the feed unreadable, not the run fail"
rm "$DOC"
printf '[{"external_desc": "x", "begin": "0001-01-01T00:30:00+01:00", "end": null}]' >"$TMP/overflow.json"
STUB_STATUS="$TMP/overflow.json" run "$OUT"
expect_status 0
expect_line "**Unreadable:** \`https://status.search.google.com/incidents.json\` could not be read (\`its body is not the incident list this script reads: OverflowError: date value out of range\`), so this section lists nothing. Read the Search Status Dashboard by hand."

# Each updates value below breaks the shape the section reads: a null (only a
# missing key or an empty list means no updates), an entry that is not an
# object, a text that is not a string, a missing when. The entry is outside the
# window, so the whole feed is checked, not only the entries listed.
for updates in 'null' '["x"]' '[{"when": "2026-12-01T00:00:00+00:00", "text": 5}]' '[{"text": "no when"}]'; do
  CASE="a malformed updates value makes the feed unreadable, not the run fail: $updates"
  rm "$DOC"
  printf '[{"external_desc": "x", "begin": "2026-12-20T00:00:00+00:00", "end": null, "updates": %s}]' "$updates" >"$TMP/bad-updates.json"
  STUB_STATUS="$TMP/bad-updates.json" run "$OUT"
  expect_status 0
  expect_line "**Unreadable:** \`https://status.search.google.com/incidents.json\` could not be read (\`its body is not the incident list this script reads: ValueError: an entry's updates are not a list of objects with string when and text\`), so this section lists nothing. Read the Search Status Dashboard by hand."
  expect_no_text "| Incident |"
done

CASE="an update time without an offset makes the feed unreadable"
rm "$DOC"
printf '[{"external_desc": "x", "begin": "2026-11-20T00:00:00+00:00", "end": null, "updates": [{"when": "2026-11-20T01:00:00", "text": "t"}]}]' >"$TMP/naive-update.json"
STUB_STATUS="$TMP/naive-update.json" run "$OUT"
expect_status 0
expect_line "**Unreadable:** \`https://status.search.google.com/incidents.json\` could not be read (\`its body is not the incident list this script reads: ValueError: no offset\`), so this section lists nothing. Read the Search Status Dashboard by hand."

CASE="no promote in the window"
rm "$DOC"
g remote set-url origin "$TMP/quiet.git"
run "$OUT"
expect_status 0
expect_line "The tags were read and no promote is dated 2026-11-09 → 2026-12-06."
expect_no_text "| Tag |"

CASE="the tags cannot be read"
rm "$DOC"
g remote set-url origin "$TMP/no-such-remote.git"
run "$OUT"
expect_status 0
grep -q '^\*\*Unreadable:\*\* the prod-\* tags could not be read (`git ls-remote origin failed (' "$DOC" \
  || fail "expected the promotes section to say the tags are unreadable"
expect_no_text "no promote is dated"
g remote set-url origin "$TMP/origin.git"

CASE="a reversed window is refused before any snapshot runs"
run "$TMP/reversed" --since 2026-12-06 --until 2026-11-09
expect_status 1
expect_stderr "--since (2026-12-06) must not be after --until (2026-11-09)"
expect_shim_log ""
[ -e "$TMP/reversed" ] && fail "expected no output directory for a refused window"

CASE="the two windows' filters differ"
OUT="$TMP/filters-differ"
snapshot "$OUT" 2026-10-12 2026-11-08
standard_docs "$OUT"
python3 - "$OUT/traffic-snapshot-2026-10-12_2026-11-08.md" <<'PY'
import sys
path = sys.argv[1]
text = open(path).read()
old = "Filter, left-out segments removed: `referrerHostname eq 'google.com' and osName ne 'GNU/Linux'`"
assert text.count(old) == 1
open(path, "w").write(text.replace(old, old.replace("GNU/Linux", "Windows")))
PY
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_line "**The two windows' google.com filters differ, so their visitor figures do not compare.**"

CASE="a traffic doc with split lines but no split headings is not read"
OUT="$TMP/renamed-split"
standard_docs "$OUT"
python3 - "$OUT/traffic-snapshot-2026-11-09_2026-12-06.md" <<'PY'
import sys
path = sys.argv[1]
text = open(path).read()
for heading in ("### By operating system", "### Daily, left-out segments removed"):
    assert text.count(heading + "\n") == 1
    text = text.replace(heading + "\n", heading + " (renamed)\n")
open(path, "w").write(text)
PY
run "$OUT"
expect_status 4
read_doc "$OUT" 2026-11-09 2026-12-06
expect_stderr "traffic-snapshot-2026-11-09_2026-12-06.md was not read: it carries left-out-segments lines without their headings"
expect_no_text "no split in this capture"

CASE="a marked figure never prints as the mark itself"
OUT="$TMP/just-over"
awk -F '\t' -v OFS='\t' '
  BEGIN {
    split("143 143 143 143 143 143 142", clicks, " ")
    split("215 214 214 214 214 215 215", kept, " ")
  }
  $1 >= "2026-11-16" && $1 <= "2026-11-22" {
    n++; $2 = clicks[n]; $5 = kept[n] + 1; $6 = kept[n] + 1; $7 = kept[n]; $8 = kept[n]
  }
  {print}' "$STUB_DATA/days.tsv" >"$TMP/days-just-over.tsv"
STUB_DAYS="$TMP/days-just-over.tsv" run "$OUT" --since 2026-11-16 --until 2026-11-22
expect_status 0
read_doc "$OUT" 2026-11-16 2026-11-22
# 1501 / 1000 rounds to 1.50 at two places, so it prints a third.
expect_week_rows "| 2026-11-16 | this | 1000 | 3500 | 28.57% | 8.0 | 1508 | 1501 | 7 | 214.4 | 1.00 | 1.501 | **above 1.5** |"

CASE="each headline column counts served days against its own window"
OUT="$TMP/short-window"
snapshot "$OUT" 2026-11-02 2026-11-29
run "$OUT" --since 2026-11-30 --until 2026-12-06
expect_status 0
read_doc "$OUT" 2026-11-30 2026-12-06
expect_line "| Search Console days served | 28 of 28 | 5 of 7 |"

CASE="a window ending inside the Search Console lag is refused"
run "$TMP/in-lag" --since 2026-12-01 --until 2026-12-10
expect_status 1
expect_stderr "--until (2026-12-10) is inside Search Console's three-day lag; the latest end on 2026-12-12 is 2026-12-09"
expect_shim_log ""

# ---------------------------------------------------------------- scorecard

# The two snapshot docs' three cells per week, from days.tsv through the stub.
CASE="the scorecard joins the accounts totals with both windows' snapshot docs"
OUT="$TMP/scorecard"
snapshot "$OUT" 2026-10-12 2026-11-08
standard_docs "$OUT"
accounts_doc "$OUT"
accounts_sum="$(cksum <"$OUT/accounts-snapshot-2026-12-12-totals.md")"
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
[ "$(grep -m 1 '^## ' "$DOC")" = "## Weekly scorecard" ] || fail "the scorecard is not the read's first section"
expect_line "Accounts figures: \`accounts-snapshot-2026-12-12-totals.md\`, a read-only, totals-only read of production dated 2026-12-12."
expect_score_rows "| 2026-10-12 | 3 | not recorded | not recorded | not recorded | not recorded | 14 | 175 | 28 |
| 2026-10-19 | 0 | not recorded | not recorded | not recorded | not recorded | 14 | 175 | 28 |
| 2026-10-26 | 4 | not recorded | not recorded | not recorded | not recorded | 14 | 175 | 28 |
| 2026-11-02 | 2 | 1 (partly recorded) | 0 (partly recorded) | 1 of 2 | 2 of 2 | 14 | 175 | 28 |
| 2026-11-09 | 5 | 7 (partly recorded) | 3+ (partly recorded) | 2 of 5 | 3 of 4 | 14 | 325 | 42 |
| 2026-11-16 | 6 | 8 | 4+ | 1 of 6 | too new | 100 | 875 | 302 |
| 2026-11-23 | 7 | 9 | 5 | 0 of 0 | too new | 100 | 875 | 298 |
| 2026-11-30 | 8 | 0 | 0 | too new | too new | 25 (5 of 7 days) | 310 (5 of 7 days) | 140 |"
[ "$(cksum <"$OUT/accounts-snapshot-2026-12-12-totals.md")" = "$accounts_sum" ] || fail "the accounts doc changed"
expect_line "From \`accounts-snapshot-2026-12-12-totals.md\`, like the accounts figures above. A week that doc does not cover says \"not read\"."
expect_line "| Week of | Ticket links clicked | Music players opened in show lists | Pages shared | Calendar adds | Bandcamp or Spotify links clicked |"
expect_action_rows "| 2026-10-12 | not read | not read | not read | not read | not read |
| 2026-10-19 | not read | not read | not read | not read | not read |
| 2026-10-26 | not recorded | not recorded | not recorded | not recorded | not recorded |
| 2026-11-02 | not recorded | not recorded | not recorded | not recorded | not recorded |
| 2026-11-09 | 4 (1 signed in, partly recorded) | 0 (0 signed in, partly recorded) | 2 (0 signed in, partly recorded) | 1 (1 signed in, partly recorded) | 9 (3 signed in, partly recorded) |
| 2026-11-16 | 0 (0 signed in) | 21 (2 signed in) | 5 (5 signed in) | 3 (0 signed in) | 40 (4 signed in) |
| 2026-11-23 | not recorded | not recorded | not recorded | not recorded | not recorded |
| 2026-11-30 | 6 (2 signed in) | 18 (0 signed in) | 0 (0 signed in) | 2 (1 signed in) | 33 (5 signed in) |"
expect_week_rows "$PREVIOUS_ROWS
$CURRENT_ROWS"

CASE="without a totals doc the accounts cells say not read, and nothing reads the database"
rm "$DOC" "$OUT/accounts-snapshot-2026-12-12-totals.md"
# A full doc is not a totals doc, and neither is one dated after today.
printf 'x\n' >"$OUT/accounts-snapshot-2026-12-12.md"
printf 'x\n' >"$OUT/accounts-snapshot-2026-12-13-totals.md"
run "$OUT"
expect_status 0
expect_shim_log ""
expect_line "**The accounts figures were not read:** there is no \`accounts-snapshot-<date>-totals.md\` dated today or earlier in the output directory. The scheduled weekly job captures one; this script never reads the production database."
expect_line "| 2026-11-16 | not read | not read | not read | not read | not read | 100 | 875 | 302 |"
expect_line "**The visitor actions were not read:** they come from the accounts totals doc, which was not read."

# actions_doc <out-dir> <sed expression>: the standard docs and a totals doc after the edit.
actions_doc() {
  local doc="$1/accounts-snapshot-2026-12-12-totals.md"
  rm -rf "$1"
  standard_docs "$1"
  accounts_doc "$1"
  sed "$2" "$doc" >"$TMP/edited"
  cmp -s "$TMP/edited" "$doc" && fail "the edit changed nothing"
  cat "$TMP/edited" >"$doc"
}

CASE="a totals doc from before the visitor actions keeps its accounts figures and exits 0"
OUT="$TMP/scorecard-no-actions"
actions_doc "$OUT" '/^## 14\. /,$d'
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_line "**The visitor actions were not read:** \`accounts-snapshot-2026-12-12-totals.md\` was written before it held them."
expect_action_rows "$(printf '%s\n' '| 2026-10-12 |' '| 2026-10-19 |' '| 2026-10-26 |' '| 2026-11-02 |' | sed 's/$/ not read | not read | not read | not read | not read |/')
$ACTIONS_NOT_READ"
expect_line "| 2026-11-16 | 6 | 8 | 4+ | 1 of 6 | too new | 100 | 875 | 302 |"

CASE="a database without the visitor actions table reads as not recorded and exits 0"
OUT="$TMP/scorecard-actions-absent"
cp "$STUB_TABLES/visitor_actions.tsv" "$TMP/actions-whole"
cp "$STUB_TABLES/recording.tsv" "$TMP/recording-whole"
{ tsv "$ACTIONS_HEADER"; for week in 2026-11-09 2026-11-16 2026-11-23 2026-11-30; do tsv "$week~$NO_ACTIONS"; done; } >"$STUB_TABLES/visitor_actions.tsv"
sed 's/^\(visitor actions\).*/\1~not recorded yet (no table)~not_recorded~not_recorded/' "$TMP/recording-whole" | tr '~' '\t' >"$STUB_TABLES/recording.tsv"
standard_docs "$OUT"
accounts_doc "$OUT"
cp "$TMP/actions-whole" "$STUB_TABLES/visitor_actions.tsv"
cp "$TMP/recording-whole" "$STUB_TABLES/recording.tsv"
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
[ "$(action_rows | grep -c '| not recorded | not recorded | not recorded | not recorded | not recorded |$')" -eq 4 ] || fail "expected four weeks not recorded: $(action_rows)"

# refused_actions <case> <sed expression> <reason>: only the actions are lost.
refused_actions() {
  CASE="a visitor actions table is refused on its own: $1"
  OUT="$TMP/scorecard-actions-refused"
  actions_doc "$OUT" "$2"
  run "$OUT"
  expect_status 4
  read_doc "$OUT" 2026-11-09 2026-12-06
  expect_stderr "WARNING: the visitor actions in accounts-snapshot-2026-12-12-totals.md were not read: $3"
  expect_line "**The visitor actions were not read:** the table in \`accounts-snapshot-2026-12-12-totals.md\` was refused ($3)."
  [ "$(action_rows | tail -n 4)" = "$ACTIONS_NOT_READ" ] || fail "expected no action figures: $(action_rows)"
  expect_line "| 2026-11-16 | 6 | 8 | 4+ | 1 of 6 | too new | 100 | 875 | 302 |"
}
refused_actions "another table version" 's/^<!-- visitor-actions-weekly v1 -->$/<!-- visitor-actions-weekly v2 -->/' "it does not have exactly one <!-- visitor-actions-weekly v1 --> line"
refused_actions "a renamed column" 's/ pages_shared | / shares | /' "its visitor actions table lacks a column this reader needs"
refused_actions "a zero where nothing was recorded" 's/ not_recorded | none |$/ 0 | none |/' "its visitor actions table has a figure that does not fit its week_days"
refused_actions "a signed-in part above its total" 's/ 40 | 4 | full |$/ 4 | 40 | full |/' "its visitor actions table has a signed-in part larger than its total"

CASE="a full run writes the snapshots and never runs the accounts script"
OUT="$TMP/scorecard-full"
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_shim_log "gsc-snapshot.sh --since 2026-11-09 --until 2026-12-06 --out $OUT
traffic-snapshot.sh --since 2026-11-09 --until 2026-12-06 --out $OUT"
[ "$(score_rows | wc -l | tr -d ' ')" -eq 4 ] || fail "expected only this window's four weeks: $(score_rows)"

CASE="an older totals doc is used, dated, and does not cover the newest week"
OUT="$TMP/scorecard-stale"
standard_docs "$OUT"
grep -v '^2026-11-30' "$STUB_TABLES/weekly.tsv" >"$TMP/weekly-stale" && cp "$STUB_TABLES/weekly.tsv" "$TMP/weekly-whole"
cp "$TMP/weekly-stale" "$STUB_TABLES/weekly.tsv"
STUB_TODAY=2026-12-05 accounts_doc "$OUT"
cp "$TMP/weekly-whole" "$STUB_TABLES/weekly.tsv"
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_line "Accounts figures: \`accounts-snapshot-2026-12-05-totals.md\`, a read-only, totals-only read of production dated 2026-12-05. **That is not today (2026-12-12):** a week it does not cover says \"not read\", and \"too new\" and the accounts counted as measurable are as of its date. On a scheduled read, today's accounts read failed; see growth-read-job.log."
# The previous window has accounts figures but no snapshot docs.
expect_line "| 2026-11-02 | 2 | 1 (partly recorded) | 0 (partly recorded) | 1 of 2 | 2 of 2 | not read | not read | not read |"
expect_line "| 2026-11-23 | 7 | 9 | 5 | 0 of 0 | too new | 100 | 875 | 298 |"
expect_line "| 2026-11-30 | not read | not read | not read | not read | not read | 25 (5 of 7 days) | 310 (5 of 7 days) | 140 |"

# refused_accounts <case> <sed expression> <reason>: the doc after the edit is
# refused, the search and visit figures stay, and the exit status says so.
refused_accounts() {
  CASE="a totals doc is refused: $1"
  OUT="$TMP/scorecard-refused"
  rm -rf "$OUT"
  standard_docs "$OUT"
  accounts_doc "$OUT"
  local doc="$OUT/accounts-snapshot-2026-12-12-totals.md"
  sed "$2" "$doc" >"$TMP/edited"
  cmp -s "$TMP/edited" "$doc" && fail "the edit changed nothing"
  cat "$TMP/edited" >"$doc"
  run "$OUT"
  expect_status 4
  read_doc "$OUT" 2026-11-09 2026-12-06
  [ "$OUTPUT" = "$DOC" ] || fail "expected stdout to name the read written, got: $OUTPUT"
  expect_stderr "WARNING: accounts-snapshot-2026-12-12-totals.md was not read: $3"
  expect_line "**The accounts figures were not read:** \`accounts-snapshot-2026-12-12-totals.md\` was found but refused ($3)."
  expect_line "| 2026-11-16 | not read | not read | not read | not read | not read | 100 | 875 | 302 |"
  expect_week_rows "$CURRENT_ROWS"
}
refused_accounts "no weekly table" '/^<!-- accounts-weekly v1 -->$/d' "it does not have exactly one <!-- accounts-weekly v1 --> line"
refused_accounts "another table version" 's/^<!-- accounts-weekly v1 -->$/<!-- accounts-weekly v2 -->/' "it does not have exactly one <!-- accounts-weekly v1 --> line"
refused_accounts "an empty weekly table" '/^| 2026-1[0-2]-[0-9][0-9] | [0-9]* | /d' "its weekly table has no rows"
refused_accounts "a renamed column" 's/ active_28d | engaged_28d_at_least / active | engaged_28d_at_least /' "its weekly table lacks a column this reader needs"
refused_accounts "an unknown word" 's/ too_new | too_new | full/ soon | too_new | full/' "its weekly table has a cell this reader does not know"
refused_accounts "half a pair" 's/ too_new | too_new | full/ 4 | too_new | full/' "its weekly table has a figure without the one it belongs to"
refused_accounts "another database" 's/^- Target: .*/- Target: the database named by the environment variable `X`/' "its Target line does not name this site's production database"
refused_accounts "another Railway project" 's/^\(- Target: .*\)`psychic-homily`/\1`something-else`/' "its Target line does not name this site's production database"
refused_accounts "another date" 's/^# Accounts snapshot .*/# Accounts snapshot 2026-12-11/' "its first line does not match its filename"

CASE="the production Target line the reader requires is the one the accounts script writes"
# shellcheck disable=SC2016 # the script's own source text
grep -Fq 'TARGET_LABEL="production (Railway project \`$CONN_RAILWAY_PROJECT\`, environment \`$RAILWAY_ENVIRONMENT\`, ' "$SCRIPT_DIR/accounts-snapshot.sh" \
  || fail "accounts-snapshot.sh writes another Target line"
grep -Fxq 'RAILWAY_PROJECT="psychic-homily"' "$SCRIPT_DIR/growth-read-job.sh" \
  || fail "the job expects another Railway project than the reader"

CASE="captures from before the mobile and iOS series say not captured"
OUT="$TMP/scorecard-frozen"
standard_docs "$OUT"
cp "$FIXTURES/gsc-snapshot-2026-10-12_2026-11-08.md" "$FIXTURES/traffic-snapshot-2026-10-12_2026-11-08.md" "$OUT/"
run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_line "| 2026-10-19 | not read | not read | not read | not read | not read | 14 | not captured | not captured |"

CASE="a day the device breakdown lacks shortens the mobile cell, and an unserved week is not a zero"
OUT="$TMP/scorecard-gaps"
awk -F '\t' -v OFS='\t' '$1 >= "2026-11-23" && $1 <= "2026-11-29" {$2 = "-"; $3 = "-"; $4 = "-"; $5 = "-"; $6 = "-"; $7 = "-"; $8 = "-"} {print}' \
  "$STUB_DATA/days.tsv" >"$TMP/days-unserved.tsv"
STUB_NO_DEVICE_DAY=2026-11-17 STUB_DAYS="$TMP/days-unserved.tsv" run "$OUT"
expect_status 0
read_doc "$OUT" 2026-11-09 2026-12-06
expect_line "| 2026-11-16 | not read | not read | not read | not read | not read | 100 | 750 (6 of 7 days) | 302 |"
expect_line "| 2026-11-23 | not read | not read | not read | not read | not read | no days served | no days served | no days served |"

CASE="a window without a complete week has no scorecard rows"
OUT="$TMP/scorecard-short"
run "$OUT" --since 2026-12-01 --until 2026-12-05
expect_status 0
read_doc "$OUT" 2026-12-01 2026-12-05
expect_line "No complete Monday-to-Sunday week lies inside the windows, so there are no rows."
expect_score_rows ""

# ---------------------------------------------------------------- result

if [ "$FAILURES" -gt 0 ]; then
  echo "growth-read_test: $FAILURES failure(s)"
  exit 1
fi
echo "growth-read_test: all cases passed"
