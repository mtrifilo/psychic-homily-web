#!/usr/bin/env bash
#
# Capture a durable traffic snapshot from the Vercel Web Analytics REST API.
#
# WHY THIS EXISTS
# ---------------
# Vercel serves only a bounded trailing window of Web Analytics data —
# ~12 months on the current Pro plan, but the plan tier has changed under
# this project before, so re-probe before relying on the limit. Anything
# older than the window is gone: no export, no archive, no support path.
# A month that nobody captured within the window is a month that never
# happened. This script turns what used to be a hand-run curl sequence into
# one reproducible command so the capture actually gets done on schedule.
#
# Run it monthly, BEFORE the retention window rolls past the month you care
# about. The generated markdown (in gitignored docs/research/) is the durable
# record — and it lives ONLY on this machine: docs/ is deliberately
# gitignored and no off-machine copy exists as of 2026-08, so preservation
# beyond this machine is an open question, not a solved one.
#
# The monthly capture is a PAIR: run scripts/gsc-snapshot.sh over the same
# window for the Search Console side (impressions, queries, CTR, position) —
# Vercel sees only the clicks that became visits. Both scripts default their
# window end to today-3 (GSC data lags 2-3 days), so bare same-day paired
# runs cover the same window and produce name-linked files; explicit
# --since/--until on both is still preferred for reproducibility.
# scripts/growth-read.sh runs the pair over the standard growth-read window
# and joins the two docs into weekly rows.
#
# Usage:
#   scripts/traffic-snapshot.sh [--out DIR] [--days N] [--since DATE] [--until DATE] [--force]
#
#   --out DIR      Directory to write the snapshot into. Default: docs/research
#                  relative to the repo root. NOTE: docs/ is gitignored and is
#                  absent from fresh worktrees, so pass --out explicitly when
#                  running anywhere other than the main checkout.
#   --days N       Length of the trailing window in days. Default: 28.
#   --since DATE   Explicit window start (YYYY-MM-DD). Overrides --days.
#   --until DATE   Explicit window end (YYYY-MM-DD), inclusive. Default: three
#                  days before today (UTC), matching gsc-snapshot.sh so bare
#                  paired runs cover the same window. (Vercel itself serves
#                  data through today; pass --until explicitly for a
#                  right-up-to-now unpaired read.)
#   --force        Overwrite an existing snapshot for this window (refused by
#                  default).
#
# Requires: bash, curl, jq, python3, and VERCEL_API_KEY in the environment
# (`source ~/.zshrc`).

set -euo pipefail

# --- Configuration ----------------------------------------------------------

# Overridable so the script can be pointed at another project without edits.
PROJECT_ID="${VERCEL_PROJECT_ID:-prj_5Nl7trgVEwUg9pqYL14IeOLjEXHl}"
TEAM_ID="${VERCEL_TEAM_ID:-team_TwamRjiOUoFPT99apHURROD4}"
API_BASE="${VERCEL_ANALYTICS_API:-https://api.vercel.com/v1/query/web-analytics}"

REFERRER_LIMIT=15
PAGE_LIMIT=30
SEGMENT_LIMIT=10

WINDOW_DAYS=28
SINCE=""
UNTIL=""
OUT_DIR=""
FORCE=0

# --- Helpers ----------------------------------------------------------------

die() {
  printf 'traffic-snapshot: %s\n' "$1" >&2
  exit 1
}

usage() {
  cat <<'USAGE'
Capture a durable traffic snapshot from the Vercel Web Analytics REST API.

Usage:
  scripts/traffic-snapshot.sh [--out DIR] [--days N] [--since DATE] [--until DATE] [--force]

  --out DIR      Directory to write the snapshot into. Default: docs/research
                 relative to the repo root. docs/ is gitignored and absent from
                 fresh worktrees, so pass this explicitly outside the main
                 checkout.
  --days N       Length of the trailing window in days. Default: 28.
  --since DATE   Explicit window start (YYYY-MM-DD). Overrides --days.
  --until DATE   Explicit window end (YYYY-MM-DD), inclusive. Default: three
                 days before today (UTC), matching gsc-snapshot.sh so bare
                 paired runs cover the same window.
  --force        Overwrite an existing snapshot for this window. Refused by
                 default, because the generated doc carries hand-written
                 analysis.

Requires VERCEL_API_KEY in the environment (source ~/.zshrc), plus curl, jq,
and python3.
USAGE
}

# The final stdout line is this script's machine-readable contract (the path it
# wrote), so usage text on the error path must go to stderr or a caller doing
# `path="$(traffic-snapshot.sh --typo)"` captures the whole help block as a path.
usage_and_exit() {
  if [ "${1:-0}" -eq 0 ]; then usage; else usage >&2; fi
  exit "${1:-0}"
}

# Reject a missing value that would otherwise swallow the next flag, so
# `--out --days 7` reports the real mistake instead of dying on a stray `7`.
require_value() {
  case "${2:-}" in
    ''|--*) die "$1 requires a value" ;;
  esac
}

# Shift an ISO date by N days. python3 rather than `date -d` / `date -v`, which
# are mutually incompatible between GNU and BSD userlands.
shift_date() {
  python3 -c '
import datetime, sys
base = datetime.date.fromisoformat(sys.argv[1])
print(base + datetime.timedelta(days=int(sys.argv[2])))
' "$1" "$2"
}

require_iso_date() {
  # The glob is not redundant with the Python parse below. `date.fromisoformat`
  # widened in Python 3.11 to accept `20260813` and `2026-W33-1`, which would
  # pass validation and then flow verbatim into the query string and the doc's
  # window header. Pinning the shape here keeps behavior identical across
  # interpreter versions.
  case "$1" in
    [0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]) ;;
    *) die "invalid date '$1' for $2 (expected YYYY-MM-DD)" ;;
  esac
  python3 -c '
import datetime, sys
try:
    datetime.date.fromisoformat(sys.argv[1])
except ValueError:
    sys.exit(1)
' "$1" || die "invalid date '$1' for $2 (expected YYYY-MM-DD)"
}

# pages_per_visit <visitors> <pageviews>
#
# Two decimals, rounded half-up in exact decimal arithmetic so a tie such as
# 201/200 prints 1.01 rather than a binary-float 1.00. "n/a" for zero visitors.
pages_per_visit() {
  python3 -c '
import decimal, sys
visitors, pageviews = int(sys.argv[1]), int(sys.argv[2])
if visitors == 0:
    print("n/a")
else:
    ratio = decimal.Decimal(pageviews) / decimal.Decimal(visitors)
    print(ratio.quantize(decimal.Decimal("0.01"), rounding=decimal.ROUND_HALF_UP))
' "$1" "$2"
}

# find_prior_capture <dir> <since> <until>
#
# Prints "<file> TAB <since> TAB <until> TAB <overlap-days>" for the most recent
# window-keyed snapshot in <dir> with the same window length as <since>..<until>
# that ends before <until>, or nothing when there is none. Same length only: a
# since-launch rollup beside 28-day captures is a different series.
# Capture-date-named files do not match the pattern and are never selected.
# find_prior_queue in gsc-snapshot.sh applies the same selection rule to the
# zero-click queue files; the two change together.
find_prior_capture() {
  python3 -c '
import datetime, os, re, sys
directory, since, until = sys.argv[1:4]
start = datetime.date.fromisoformat(since)
end = datetime.date.fromisoformat(until)
pattern = re.compile(r"traffic-snapshot-([0-9]{4}-[0-9]{2}-[0-9]{2})_([0-9]{4}-[0-9]{2}-[0-9]{2})\.md")
try:
    names = os.listdir(directory)
except FileNotFoundError:
    names = []
best = None
for name in names:
    match = pattern.fullmatch(name)
    if not match:
        continue
    try:
        prior_start = datetime.date.fromisoformat(match.group(1))
        prior_end = datetime.date.fromisoformat(match.group(2))
    except ValueError:
        continue
    if prior_end >= end or prior_end - prior_start != end - start:
        continue
    if best is None or (prior_end, prior_start) > (best[2], best[1]):
        best = (name, prior_start, prior_end)
if best is not None:
    overlap = max(0, (best[2] - start).days + 1)
    print(f"{best[0]}\t{best[1]}\t{best[2]}\t{overlap}")
' "$1" "$2" "$3"
}

# read_prior_depth <file> <since> <until> <google-filter>
#
# Prints "<google-visitors> <google-pageviews> <total-visitors> <total-pageviews>"
# from a previous snapshot's machine-captured tables, or exits non-zero with a
# one-line reason on stderr. The google.com figures are summed from that doc's
# Google organic daily table and the visitor sum must equal its own headline
# count (the doc has no pageview headline, so pageviews are taken as written);
# the totals come from its headline line; its Filter line must name
# <google-filter>. Each
# anchor it reads (the Window, headline, and Filter lines, the Google organic,
# Daily, and Landing pages headings, the daily table rows) is a line this
# script's own doc template emits, and each must appear exactly once. Any shape
# it does not recognise is a refusal, never a partial read, so a template
# change degrades to "no prior figure" rather than to a wrong one.
read_prior_depth() {
  python3 -c '
import re, sys

def refuse(reason):
    print(reason, file=sys.stderr)
    sys.exit(1)

path, since, until, google_filter = sys.argv[1:5]
try:
    with open(path, encoding="utf-8") as handle:
        lines = handle.read().split("\n")
except (OSError, UnicodeDecodeError) as exc:
    refuse(f"could not read it: {type(exc).__name__}")

window = [line for line in lines if line.startswith("**Window:** ")]
if len(window) != 1 or not window[0].startswith(f"**Window:** {since} → {until} ("):
    refuse("its Window line does not match its filename")

totals = [m for m in (re.fullmatch(r"\*\*([0-9]+) visitors · ([0-9]+) pageviews\*\* \(raw, uncorrected\)\.", line) for line in lines) if m]
if len(totals) != 1:
    refuse("it has no single headline totals line")

def index_of(heading):
    if lines.count(heading) != 1:
        refuse(f"it does not have exactly one {heading} heading")
    return lines.index(heading)

section = index_of("## Google organic")
daily = index_of("### Daily")
landing = index_of("### Landing pages")
if not section < daily < landing:
    refuse("its Google organic headings are out of order")
headline = [m for m in (re.match(r"\*\*([0-9]+) google\.com-referred visitors\*\*", line) for line in lines[section:daily]) if m]
if len(headline) != 1:
    refuse("it has no single google.com headline count")
filters = [line for line in lines[section:daily] if line.startswith("Filter: ")]
if filters != [f"Filter: `{google_filter}`"]:
    refuse("its google.com filter is not the current one")

visitors = pageviews = 0
for line in lines[daily + 1:landing]:
    if not line.startswith("|"):
        continue
    row = re.fullmatch(r"\| [0-9]{4}-[0-9]{2}-[0-9]{2} \| ([0-9]+) \| ([0-9]+) \|", line)
    if row:
        visitors += int(row.group(1))
        pageviews += int(row.group(2))
    elif line not in ("| Date | Visitors | Pageviews |", "| --- | ---: | ---: |", "| _no data in this window_ | | |"):
        refuse("its google.com daily table has an unrecognised row")
if visitors != int(headline[0].group(1)):
    refuse("its google.com daily table does not sum to its headline count")

print(visitors, pageviews, totals[0].group(1), totals[0].group(2))
' "$1" "$2" "$3" "$4"
}

# depth_row <label> <since> <until> <visitors> <pageviews>: one Depth table row.
depth_row() {
  local ratio
  ratio="$(pages_per_visit "$4" "$5")" || return 1
  printf '| %s | %s → %s | %s | %s | %s |' "$1" "$2" "$3" "$4" "$5" "$ratio"
}

# --- Argument parsing -------------------------------------------------------

while [ $# -gt 0 ]; do
  case "$1" in
    --out)   require_value --out "${2:-}";   OUT_DIR="$2"; shift 2 ;;
    --days)  require_value --days "${2:-}";  WINDOW_DAYS="$2"; shift 2 ;;
    --since) require_value --since "${2:-}"; SINCE="$2"; shift 2 ;;
    --until) require_value --until "${2:-}"; UNTIL="$2"; shift 2 ;;
    --force) FORCE=1; shift ;;
    -h|--help) usage_and_exit 0 ;;
    *) printf 'traffic-snapshot: unknown argument %s\n\n' "$1" >&2; usage_and_exit 1 ;;
  esac
done

command -v curl    >/dev/null 2>&1 || die "curl is required"
command -v jq      >/dev/null 2>&1 || die "jq is required"
command -v python3 >/dev/null 2>&1 || die "python3 is required"

[ -n "${VERCEL_API_KEY:-}" ] || die "VERCEL_API_KEY is not set (try: source ~/.zshrc)"

# Pin the API base to Vercel's host over HTTPS: the bearer token is attached
# to every request, so a stray override (typo, inherited env) would otherwise
# ship the credential in cleartext or to an arbitrary host — silently, since
# the script would just report an HTTP error.
case "$API_BASE" in
  https://api.vercel.com/*) ;;
  *) die "VERCEL_ANALYTICS_API must be an https://api.vercel.com endpoint (got: ${API_BASE})" ;;
esac

case "$WINDOW_DAYS" in
  ''|*[!0-9]*) die "--days must be a positive integer, got '$WINDOW_DAYS'" ;;
esac
# Normalize before any $(( )) sees it: a leading zero ("08") would otherwise
# be read as octal — an arithmetic error, or a silently smaller window.
WINDOW_DAYS=$((10#$WINDOW_DAYS))
[ "$WINDOW_DAYS" -gt 0 ] || die "--days must be greater than zero"

# Default matches gsc-snapshot.sh (GSC data lags 2-3 days), so bare same-day
# paired runs land on the same window and the same filename stem. Vercel
# itself serves data through today; override --until for an unpaired read.
[ -n "$UNTIL" ] || UNTIL="$(shift_date "$(date -u +%Y-%m-%d)" -3)"
require_iso_date "$UNTIL" "--until"

if [ -n "$SINCE" ]; then
  require_iso_date "$SINCE" "--since"
else
  SINCE="$(shift_date "$UNTIL" "-$((WINDOW_DAYS - 1))")"
fi

# Recompute the span from the resolved dates rather than trusting --days, which
# is meaningless once --since is given explicitly. The daily-series limit and
# the window label in the generated doc both depend on this being the real span.
WINDOW_DAYS="$(python3 -c '
import datetime, sys
start = datetime.date.fromisoformat(sys.argv[1])
end = datetime.date.fromisoformat(sys.argv[2])
if start > end:
    sys.exit(1)
print((end - start).days + 1)
' "$SINCE" "$UNTIL")" || die "--since ($SINCE) must not be after --until ($UNTIL)"

# Strip trailing slashes so the reported path does not come out doubled.
while [ "${OUT_DIR}" != "${OUT_DIR%/}" ] && [ -n "${OUT_DIR%/}" ]; do
  OUT_DIR="${OUT_DIR%/}"
done

if [ -z "$OUT_DIR" ]; then
  REPO_ROOT="$(git rev-parse --show-toplevel 2>/dev/null)" \
    || die "not inside a git repo; pass --out explicitly"
  OUT_DIR="$REPO_ROOT/docs/research"
fi

# Vercel resolves `until` differently depending on the grouping dimension.
# Verified 2026-08-18 against the live API:
#   - visits/count and time groupings (by=day) read `until=D` as the END of day
#     D, echoing an effective end of D+1T00:00.
#   - Non-time groupings (by=requestPath, by=referrerHostname, by=country, ...)
#     read `until=D` as D at 01:00, which drops nearly all of day D.
# Left uncorrected, the breakdown sections silently cover one day less than the
# headline totals and the sections do not reconcile. Sending the day AFTER the
# window end to the non-time groupings realigns them, at the cost of a one-hour
# overhang past midnight. That trade is recorded in the generated doc.
DIM_UNTIL="$(shift_date "$UNTIL" 1)"

CAPTURED_ON="$(date -u +%Y-%m-%d)"
# Keyed on the WINDOW, not the capture date, matching gsc-snapshot.sh: the
# paired artifacts link by name, several same-day runs over different windows
# (e.g. a monthly 28-day plus a quarterly 90-day) cannot collide, and --force
# can no longer destroy a DIFFERENT window's hand-annotated snapshot. Files
# from before this change keep their capture-date names; they are historical.
DOC_NAME="traffic-snapshot-${SINCE}_${UNTIL}.md"

# Early check so a mistaken re-run fails immediately instead of after a
# dozen API calls; the publication step's `mv -n` is what actually closes the
# overwrite race.
if [ -e "$OUT_DIR/$DOC_NAME" ] && [ "$FORCE" -ne 1 ]; then
  die "$OUT_DIR/$DOC_NAME already exists; move it or pass --force to overwrite"
fi

# --- API access -------------------------------------------------------------

# Everything is staged in a scratch directory and moved into place only after
# every request has succeeded, so a mid-run API failure can never leave a
# half-written snapshot that later reads as a complete record.
WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/traffic-snapshot.XXXXXX")"
cleanup() { rm -rf "$WORK_DIR"; }
trap cleanup EXIT

# api_get <outfile> <endpoint> <query-string> [odata-filter]
#
# Fails the whole script on any transport error, any non-200 status, or any
# response carrying an `error` object. Vercel returns 200-with-error-body in
# some cases, so the status code alone is not a sufficient check.
api_get() {
  local out_file endpoint query filter url status message
  out_file="$1"
  endpoint="$2"
  query="$3"
  filter="${4:-}"

  url="${API_BASE}/${endpoint}?teamId=${TEAM_ID}&projectId=${PROJECT_ID}&${query}"

  set -- -sS --max-time 60 -o "$out_file" -w '%{http_code}' \
    --proto '=https' --proto-redir '=https' -K -
  if [ -n "$filter" ]; then
    set -- "$@" -G --data-urlencode "filter=${filter}"
  fi

  # The credential goes in over stdin as a curl config rather than as a -H
  # argument, which would expose it in `ps` output to every process on the box
  # for the life of the request.
  if ! status="$(printf 'header = "Authorization: Bearer %s"\n' "$VERCEL_API_KEY" \
      | curl "$@" "$url")"; then
    die "request to ${endpoint} failed (curl transport error)"
  fi

  if [ "$status" != "200" ]; then
    message="$(jq -r '.error.message // "no error message in body"' "$out_file" 2>/dev/null \
      || echo "unparseable response body")"
    die "${endpoint} returned HTTP ${status}: ${message}"
  fi

  if ! jq -e 'type == "object"' "$out_file" >/dev/null 2>&1; then
    die "${endpoint} returned a non-JSON response"
  fi

  if jq -e 'has("error")' "$out_file" >/dev/null 2>&1; then
    message="$(jq -r '.error.message // "unspecified error"' "$out_file")"
    die "${endpoint} returned an error payload: ${message}"
  fi
}

# Report the window the API resolved the request to, which is not always the one
# asked for: this echo is what exposed the per-dimension `until` quirk handled
# above. It is the resolved REQUEST, not proof of what was served, so it cannot
# confirm the data is complete.
#
# The explicit null check is load-bearing. String interpolation happily renders a
# missing `.query` as the literal "null → null" and exits 0, so without it every
# caller's `|| die` guard would be unreachable and a schema change on Vercel's
# side would durably record "null → null" in all six sections of a snapshot the
# script reported as successful.
effective_window() {
  jq -re '
    if (.query.since == null) or (.query.until == null)
    then error("response is missing query.since/query.until")
    else "\(.query.since) → \(.query.until)"
    end
  ' "$1"
}

TIME_QUERY="since=${SINCE}&until=${UNTIL}"
DIM_QUERY="since=${SINCE}&until=${DIM_UNTIL}"
GOOGLE_FILTER="referrerHostname eq 'google.com'"
# Segments of the google.com-referred series that are not search visitors: each
# entry is one `<dimension> eq '<value>'` term, and the second google.com daily
# series negates every entry. GNU/Linux is here because its google.com-referred
# visits (desktop, one page each) rose from 2026-11-20 while Search Console
# clicks did not; what runs them is not known. GOOGLE_FILTER stays unfiltered
# so earlier captures stay comparable. Changing this list also changes: the
# reason given in trap 8 of the doc template below, the filter the stub curl
# recognises (scripts/testdata/snapshot-stub/curl) and the tests' expected
# lines, and the segments in .claude/skills/psy-growth-check (health.py, references).
GOOGLE_LEFT_OUT_SEGMENTS=("osName eq 'GNU/Linux'")

# Few crawlers seen here claim iOS, so this series is the best trend for all real
# visits. The same filter is in .claude/skills/psy-growth-check/health.py.
IOS_FILTER="osName eq 'iOS'"

GOOGLE_KEPT_FILTER="$GOOGLE_FILTER"
LEFT_OUT_LIST=""
for segment in "${GOOGLE_LEFT_OUT_SEGMENTS[@]}"; do
  # The negation below is a plain text swap, so anything but this exact shape
  # (a second ` eq `, a quote inside the value, an `or`) would yield a filter
  # that silently means something else.
  [[ "$segment" =~ ^[A-Za-z]+\ eq\ \'[^\']+\'$ ]] \
    || die "GOOGLE_LEFT_OUT_SEGMENTS entry is not <dimension> eq '<value>': $segment"
  GOOGLE_KEPT_FILTER="${GOOGLE_KEPT_FILTER} and ${segment/ eq / ne }"
  LEFT_OUT_LIST="${LEFT_OUT_LIST:+${LEFT_OUT_LIST}, }\`${segment}\`"
done

# Series length is bounded by the window, plus slack for the exclusive end.
DAY_LIMIT=$((WINDOW_DAYS + 2))

echo "traffic-snapshot: querying ${SINCE} → ${UNTIL} ..." >&2

api_get "$WORK_DIR/count.json"      "visits/count"     "$TIME_QUERY"
api_get "$WORK_DIR/referrers.json"  "visits/aggregate" "${DIM_QUERY}&by=referrerHostname&limit=${REFERRER_LIMIT}"
api_get "$WORK_DIR/pages.json"      "visits/aggregate" "${DIM_QUERY}&by=requestPath&limit=${PAGE_LIMIT}"
api_get "$WORK_DIR/daily.json"      "visits/aggregate" "${TIME_QUERY}&by=day&limit=${DAY_LIMIT}"
api_get "$WORK_DIR/ios-daily.json"  "visits/aggregate" "${TIME_QUERY}&by=day&limit=${DAY_LIMIT}" "$IOS_FILTER"
api_get "$WORK_DIR/google-daily.json" "visits/aggregate" "${TIME_QUERY}&by=day&limit=${DAY_LIMIT}" "$GOOGLE_FILTER"
api_get "$WORK_DIR/google-pages.json" "visits/aggregate" "${DIM_QUERY}&by=requestPath&limit=${PAGE_LIMIT}" "$GOOGLE_FILTER"
api_get "$WORK_DIR/google-os.json" "visits/aggregate" "${DIM_QUERY}&by=osName&limit=${SEGMENT_LIMIT}" "$GOOGLE_FILTER"
api_get "$WORK_DIR/google-kept-daily.json" "visits/aggregate" "${TIME_QUERY}&by=day&limit=${DAY_LIMIT}" "$GOOGLE_KEPT_FILTER"

# Automation segments. The interpretation traps below tell the reader to check
# browser, OS, and country mix for crawler signatures; capturing them here means
# that check stays possible after the retention window has rolled past.
api_get "$WORK_DIR/browsers.json" "visits/aggregate" "${DIM_QUERY}&by=browserName&limit=${SEGMENT_LIMIT}"
api_get "$WORK_DIR/os.json"       "visits/aggregate" "${DIM_QUERY}&by=osName&limit=${SEGMENT_LIMIT}"
api_get "$WORK_DIR/countries.json" "visits/aggregate" "${DIM_QUERY}&by=country&limit=${SEGMENT_LIMIT}"

# --- Rendering --------------------------------------------------------------

# Every rendered fragment is computed into a variable BEFORE the document is
# assembled, each guarded by `|| die`. Doing this inline in the heredoc instead
# would silently swallow failures: `set -e` does not propagate out of a command
# substitution, so a broken jq filter would emit an empty table and still exit
# zero, producing a partial snapshot that reads as a complete record.

# Render `.data` as a markdown table keyed on <dimension>. `label` is a jq
# reserved word, hence `pretty`. A third argument "counts" prefixes each row
# with "<visitors> TAB <pageviews> TAB" ("-" for the no-data row) for
# render_depth_table.
render_dimension_table() {
  jq -r --arg dim "$2" --arg counts "${3:-}" '
    def pretty($v):
      if $v == null then "*(unknown)*"
      elif $v == "" then "*(direct)*"
      elif $v == "Others" then "*(others, aggregated by Vercel)*"
      else "`" + $v + "`" end;
    def prefix($v; $p): if $counts == "counts" then "\($v)\t\($p)\t" else "" end;
    if (.data | length) == 0 then prefix("-"; "-") + "| _no data in this window_ | | |"
    else
      (.data[] | prefix(.visitors; .pageviews) + "| \(pretty(.[$dim])) | \(.visitors) | \(.pageviews) |")
    end
  ' "$1"
}

# render_depth_table <file> <dimension>: render_dimension_table with a pages per
# visit column, computed by pages_per_visit so every table rounds the same way.
render_depth_table() {
  local visitors pageviews row ratio
  render_dimension_table "$1" "$2" counts >"$WORK_DIR/depth-rows" || return 1
  while IFS=$'\t' read -r visitors pageviews row; do
    if [ "$visitors" = "-" ]; then
      printf '%s |\n' "$row"
      continue
    fi
    ratio="$(pages_per_visit "$visitors" "$pageviews")" || return 1
    printf '%s %s |\n' "$row" "$ratio"
  done <"$WORK_DIR/depth-rows"
}

render_day_table() {
  jq -r '
    if (.data | length) == 0 then "| _no data in this window_ | | |"
    else
      (.data[] | "| \(.timestamp | split("T")[0]) | \(.visitors) | \(.pageviews) |")
    end
  ' "$1"
}

VISITORS="$(jq -re '.data.visitors' "$WORK_DIR/count.json")" \
  || die "could not read visitor total from the API response"
PAGEVIEWS="$(jq -re '.data.pageviews' "$WORK_DIR/count.json")" \
  || die "could not read pageview total from the API response"
IOS_VISITORS="$(jq -re '[.data[].visitors] | add // 0' "$WORK_DIR/ios-daily.json")" \
  || die "could not read the iOS visitor series"
GOOGLE_VISITORS="$(jq -re '[.data[].visitors] | add // 0' "$WORK_DIR/google-daily.json")" \
  || die "could not read the google.com-referred visitor series"
# Numerator and denominator both come from the daily series: the referrer table
# covers the wider breakdown window, so mixing the two would divide across
# windows.
GOOGLE_PAGEVIEWS="$(jq -re '[.data[].pageviews] | add // 0' "$WORK_DIR/google-daily.json")" \
  || die "could not read the google.com-referred pageview series"
GOOGLE_KEPT_VISITORS="$(jq -re '[.data[].visitors] | add // 0' "$WORK_DIR/google-kept-daily.json")" \
  || die "could not read the google.com-referred visitor series with the left-out segments removed"
GOOGLE_KEPT_PAGEVIEWS="$(jq -re '[.data[].pageviews] | add // 0' "$WORK_DIR/google-kept-daily.json")" \
  || die "could not read the google.com-referred pageview series with the left-out segments removed"

# Depth table rows, current window first, then the prior capture's figures when
# one is found and reads cleanly. A prior capture that is missing or unreadable
# yields no prior rows and a note saying so; it never yields a guessed figure.
DEPTH_GOOGLE_ROWS="$(depth_row "google.com" "$SINCE" "$UNTIL" "$GOOGLE_VISITORS" "$GOOGLE_PAGEVIEWS")" \
  || die "could not compute google.com pages per visit"
DEPTH_TOTAL_ROWS="$(depth_row "All traffic, raw (includes crawlers)" "$SINCE" "$UNTIL" "$VISITORS" "$PAGEVIEWS")" \
  || die "could not compute all-traffic pages per visit"
PRIOR_CAPTURE="$(find_prior_capture "$OUT_DIR" "$SINCE" "$UNTIL")" \
  || die "could not search $OUT_DIR for a prior capture"
if [ -z "$PRIOR_CAPTURE" ]; then
  DEPTH_PRIOR_NOTE="Prior capture: none found alongside this file (no ${WINDOW_DAYS}-day \`traffic-snapshot-<since>_<until>.md\` ending before ${UNTIL}), so there is no prior figure."
else
  IFS=$'\t' read -r PRIOR_FILE PRIOR_SINCE PRIOR_UNTIL PRIOR_OVERLAP <<<"$PRIOR_CAPTURE"
  if PRIOR_COUNTS="$(read_prior_depth "$OUT_DIR/$PRIOR_FILE" "$PRIOR_SINCE" "$PRIOR_UNTIL" "$GOOGLE_FILTER" 2>"$WORK_DIR/prior-error")"; then
    read -r PRIOR_GOOGLE_VISITORS PRIOR_GOOGLE_PAGEVIEWS PRIOR_VISITORS PRIOR_PAGEVIEWS <<<"$PRIOR_COUNTS"
    PRIOR_GOOGLE_ROW="$(depth_row "google.com, prior capture" "$PRIOR_SINCE" "$PRIOR_UNTIL" "$PRIOR_GOOGLE_VISITORS" "$PRIOR_GOOGLE_PAGEVIEWS")" \
      || die "could not compute the prior google.com pages per visit"
    PRIOR_TOTAL_ROW="$(depth_row "All traffic, raw (includes crawlers), prior capture" "$PRIOR_SINCE" "$PRIOR_UNTIL" "$PRIOR_VISITORS" "$PRIOR_PAGEVIEWS")" \
      || die "could not compute the prior all-traffic pages per visit"
    DEPTH_GOOGLE_ROWS="${DEPTH_GOOGLE_ROWS}
${PRIOR_GOOGLE_ROW}"
    DEPTH_TOTAL_ROWS="${DEPTH_TOTAL_ROWS}
${PRIOR_TOTAL_ROW}"
    DEPTH_PRIOR_NOTE="Prior capture: \`${PRIOR_FILE}\`, read from its own daily and headline tables."
    if [ "$PRIOR_OVERLAP" -gt 0 ]; then
      DEPTH_PRIOR_NOTE="${DEPTH_PRIOR_NOTE} It overlaps this window by ${PRIOR_OVERLAP} days, so the two rows share those days."
    fi
  else
    DEPTH_PRIOR_NOTE="Prior capture: \`${PRIOR_FILE}\` was found but not read ($(head -n 1 "$WORK_DIR/prior-error")), so there is no prior figure."
  fi
fi

WIN_COUNT="$(effective_window "$WORK_DIR/count.json")"      || die "unreadable window: count"
WIN_REFERRERS="$(effective_window "$WORK_DIR/referrers.json")" || die "unreadable window: referrers"
WIN_PAGES="$(effective_window "$WORK_DIR/pages.json")"      || die "unreadable window: pages"
WIN_DAILY="$(effective_window "$WORK_DIR/daily.json")"      || die "unreadable window: daily"
WIN_IOS="$(effective_window "$WORK_DIR/ios-daily.json")"    || die "unreadable window: iOS daily"
WIN_GDAILY="$(effective_window "$WORK_DIR/google-daily.json")" || die "unreadable window: google daily"
WIN_GPAGES="$(effective_window "$WORK_DIR/google-pages.json")" || die "unreadable window: google pages"
WIN_GOS="$(effective_window "$WORK_DIR/google-os.json")" || die "unreadable window: google operating systems"
WIN_GKEPT="$(effective_window "$WORK_DIR/google-kept-daily.json")" || die "unreadable window: google daily, segments left out"

TBL_REFERRERS="$(render_dimension_table "$WORK_DIR/referrers.json" referrerHostname)" \
  || die "failed to render the referrer table"
TBL_PAGES="$(render_dimension_table "$WORK_DIR/pages.json" requestPath)" \
  || die "failed to render the top-pages table"
TBL_DAILY="$(render_day_table "$WORK_DIR/daily.json")" \
  || die "failed to render the daily series"
TBL_IOS="$(render_day_table "$WORK_DIR/ios-daily.json")" \
  || die "failed to render the iOS daily series"
TBL_GDAILY="$(render_day_table "$WORK_DIR/google-daily.json")" \
  || die "failed to render the google.com daily series"
TBL_GPAGES="$(render_dimension_table "$WORK_DIR/google-pages.json" requestPath)" \
  || die "failed to render the google.com landing-page table"
TBL_GKEPT="$(render_day_table "$WORK_DIR/google-kept-daily.json")" \
  || die "failed to render the google.com daily series with the left-out segments removed"
TBL_GOS="$(render_depth_table "$WORK_DIR/google-os.json" osName)" \
  || die "failed to render the google.com operating-system table"
TBL_BROWSERS="$(render_dimension_table "$WORK_DIR/browsers.json" browserName)" \
  || die "failed to render the browser table"
TBL_OS="$(render_dimension_table "$WORK_DIR/os.json" osName)" \
  || die "failed to render the OS table"
TBL_COUNTRIES="$(render_dimension_table "$WORK_DIR/countries.json" country)" \
  || die "failed to render the country table"

DOC_PATH="$WORK_DIR/$DOC_NAME"

# read_prior_depth reads these template lines back from earlier snapshots: the
# Window, headline totals, Google organic headline and Filter lines, the Google
# organic, Daily, and Landing pages headings, and the google.com daily table
# rows. Editing any of them makes every earlier snapshot report "not read".
# scripts/growth-read.sh reads the Window line, the Google organic, Daily and
# Landing pages headings, the google.com headline, Filter line and daily rows,
# and the two subsections after Landing pages (their headings, the left-out
# headline, Left out and filter lines, and the second daily table); it refuses
# a doc whose shape it does not know, so editing them makes earlier captures
# read as "not read" there. It also reads the "## iOS daily series" section's
# heading, headline and rows. scripts/testdata/growth-read/ holds a capture from
# this template that its self-test must keep reading.
# Those subsections sit after Landing pages so that no anchor above gains a
# second match: "### Daily" stays unique and the Filter and headline lines
# between Google organic and Daily stay single.

{
  cat <<EOF
# Traffic snapshot — captured ${CAPTURED_ON}

**Window:** ${SINCE} → ${UNTIL} (${WINDOW_DAYS} days, inclusive).
Source: Vercel Web Analytics REST API, captured by \`scripts/traffic-snapshot.sh\`.
The default window ends three days before capture to align with the paired
GSC capture's data lag — Vercel itself serves data through the capture date,
so a gap before "captured" above is deliberate, not a failed run (pass an
explicit \`--until\` for an unpaired right-up-to-now read).

Vercel serves only a bounded trailing window of analytics data, so this file is
the durable record. Re-run the script monthly, before the window rolls past the
month you want to keep.

---

## Read this before quoting any number

1. **"Visitors" dedupe per DAY, not per window.** One person visiting daily
   contributes up to one "visitor" per day to the window total. No visitor
   count here is a count of unique humans, and the longer the window, the more
   inflated it is.
2. **Check the automation segments before trusting anything.** The browser and
   OS tables below exist for this. A single browser or OS row holding a large
   share of pageviews against a small visitor count is a crawler, not an
   audience.
3. **Country segments at exactly 1.0 pageviews per visitor are crawlers.**
   Datacenter traffic that executes JS registers as a visitor, loads one page,
   and leaves. An exact 1.0 ratio across dozens of visitors is a signature, not
   a coincidence.
4. **A stealth crawler with an Android / Chrome Mobile user agent has been
   active since 2026-08.** It runs real Chrome with \`navigator.webdriver\`
   false and no referrer, sweeping long-tail entity pages around the clock, so
   Vercel's bot suppression does not catch it. Expect it to dominate raw
   pageviews. Subtract it before quoting growth.
5. **A client-side pageview cap (PSY-1863, PR #1917) suppresses events past
   150 per browser per UTC day.** Where it is live, no browser can contribute
   more than 150 pageviews in a day, so per-visit fingerprints above that
   ceiling cannot appear and heavy-crawler pageview totals are floored rather
   than measured. It had NOT shipped to production when this script was written
   (2026-08-18), so check whether it deployed during this window before
   comparing against a snapshot from the other side of that change.
6. **Sections do not all cover an identical window.** Vercel reads \`until\`
   as end-of-day for totals and daily series, but as 01:00 on the \`until\` day
   for breakdowns by page, referrer, browser, OS, and country. This script
   compensates by sending the following day to the breakdown queries, which
   leaves them with a one-hour overhang past the window end. Each section
   records the window the API actually used; trust that line over the header
   when reconciling.
7. **Pages per visit is ambiguous on its own.** The Depth table under Google
   organic divides pageviews by visitors (visitor-days, per trap 1). A search
   visitor who leaves after one page may have been answered (a successful
   snack) or failed by the landing, and the figure cannot tell those apart,
   so it stays ambiguous until landings are honest in the first paint
   (\`growth-and-return-2026-09.md\`). Quote the google.com row. The
   all-traffic row is there as context only and includes crawlers: quote
   Google organic + GSC, never raw Vercel totals.
8. **Quote the google.com visitor figure with the left-out segments removed.**
   The figure to quote beside Search Console clicks is the one under "Daily,
   left-out segments removed", which leaves out ${LEFT_OUT_LIST}. The
   headline under Google organic keeps every segment so it stays comparable
   with earlier captures. Why: from 2026-11-20 the google.com-referred series
   carried desktop visits from GNU/Linux, one page each, and Search Console
   clicks did not rise with them, so they are treated as automated; what
   runs them is not known.

---

## Headline totals

**${VISITORS} visitors · ${PAGEVIEWS} pageviews** (raw, uncorrected).

Effective window: \`${WIN_COUNT}\`

## By referrer

Effective window: \`${WIN_REFERRERS}\`

| Referrer | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_REFERRERS}

## Top pages

**This table is the least complete thing in this document.** Vercel caps
\`limit\` at 100 and folds everything else into one "Others" row, and the
crawler above sweeps thousands of distinct long-tail paths, so the named rows
routinely account for under 1% of window pageviews. Read this as "which pages
rank", never as a distribution of traffic, and do not compute shares from it.

Effective window: \`${WIN_PAGES}\`

| Path | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_PAGES}

## Daily series

Effective window: \`${WIN_DAILY}\`

| Date | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_DAILY}

## iOS daily series

**${IOS_VISITORS} iOS visitor-days**, summed from the daily series below: every
visit Vercel labels iOS, from search or not. The best trend here for real
visits, not a measure of audience size; it includes the owner's phone.

Filter, iOS: \`${IOS_FILTER}\`

Effective window: \`${WIN_IOS}\`

| Date | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_IOS}

## Google organic

**${GOOGLE_VISITORS} google.com-referred visitors**, summed from the daily
series below. The \`google.com\` row in the referrer table above is queried over
the slightly wider breakdown window, so the two can differ by any referral
landing in that one-hour overhang. Cite this figure with the daily series, not
against the referrer table.

Filter: \`${GOOGLE_FILTER}\`

### Depth

Pages per visit is pageviews divided by visitors. The google.com rows sum the
daily series below, so numerator and denominator cover the same window; the
all-traffic rows are the raw headline totals. Read trap 7 before quoting
either.

| Cohort | Window | Visitors | Pageviews | Pages per visit |
| --- | --- | ---: | ---: | ---: |
${DEPTH_GOOGLE_ROWS}
${DEPTH_TOTAL_ROWS}

${DEPTH_PRIOR_NOTE}

### Daily

Effective window: \`${WIN_GDAILY}\`

| Date | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_GDAILY}

### Landing pages

Effective window: \`${WIN_GPAGES}\`

| Path | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_GPAGES}

### By operating system

The google.com-referred visits of this window by operating system, with the
same filter as the headline above. A segment far above its usual share at
close to one page per visit is the pattern trap 8 describes.

Effective window: \`${WIN_GOS}\`

| OS | Visitors | Pageviews | Pages per visit |
| --- | ---: | ---: | ---: |
${TBL_GOS}

### Daily, left-out segments removed

**${GOOGLE_KEPT_VISITORS} google.com-referred visitors, left-out segments removed** (${GOOGLE_KEPT_PAGEVIEWS} pageviews), summed from the daily series below. This is the visitor figure to quote (trap 8).

Left out: ${LEFT_OUT_LIST}

Filter, left-out segments removed: \`${GOOGLE_KEPT_FILTER}\`

Effective window: \`${WIN_GKEPT}\`

| Date | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_GKEPT}

## Automation segments

Captured so trap 2 and trap 3 above stay checkable after the window expires.

### By browser

| Browser | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_BROWSERS}

### By OS

| OS | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_OS}

### By country

| Country | Visitors | Pageviews |
| --- | ---: | ---: |
${TBL_COUNTRIES}

---

## Interpretation

_Fill this in by hand. The tables above are the durable machine-captured part;_
_what the numbers mean is not something the script can know. Record at minimum:_
_which segments were excluded as bots and why, which channels grew, and what_
_changed since the previous snapshot._

- **Depth:** _google.com pages per visit this window against the prior capture_
  _(Depth table under Google organic), and what moved it or did not._

## How this was captured

\`\`\`bash
source ~/.zshrc   # provides VERCEL_API_KEY
scripts/traffic-snapshot.sh --since ${SINCE} --until ${UNTIL}
\`\`\`

Google Search Console data (impressions, queries, CTR, position) is NOT in
this file: capture it with
\`scripts/gsc-snapshot.sh --since ${SINCE} --until ${UNTIL}\`, which writes
\`gsc-snapshot-${SINCE}_${UNTIL}.md\` alongside this file. Both scripts
default their window end to today-3 (GSC data lag), so bare same-day paired
runs align; explicit dates are still preferred for reproducibility.
EOF
} >"$DOC_PATH"

mkdir -p "$OUT_DIR" || die "could not create output directory: $OUT_DIR"

# The generated doc carries a hand-written Interpretation section. Silently
# overwriting it would destroy analysis that cannot be regenerated, which is
# the opposite of what a script whose whole purpose is durability should do.
# `mv -n` never overwrites, so a destination that appeared mid-run (the
# check-then-move race the early existence test only narrows) leaves the
# staged source behind — detected and fatal — instead of clobbering.
if [ "$FORCE" -ne 1 ]; then
  mv -n "$DOC_PATH" "$OUT_DIR/$DOC_NAME" || die "could not write snapshot to $OUT_DIR"
  [ -e "$DOC_PATH" ] && die "$OUT_DIR/$DOC_NAME appeared during the run; refusing to overwrite it"
else
  mv "$DOC_PATH" "$OUT_DIR/$DOC_NAME" || die "could not write snapshot to $OUT_DIR"
fi

echo "traffic-snapshot: wrote ${OUT_DIR}/${DOC_NAME}" >&2
echo "${OUT_DIR}/${DOC_NAME}"
