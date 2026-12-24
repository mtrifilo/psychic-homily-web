#!/usr/bin/env bash
#
# Capture a durable search-demand snapshot from the Google Search Console API.
#
# WHY THIS EXISTS
# ---------------
# Vercel Web Analytics (scripts/traffic-snapshot.sh) sees only search clicks
# that became visits. Impressions, queries, CTR, and position — the demand we
# rank for but fail to convert — live in Search Console. This script captures
# that side of the funnel into a markdown record next to the Vercel snapshot.
#
# The monthly capture is a PAIR: run traffic-snapshot.sh and this script over
# the same window. Retention differs by side — the Search Analytics API
# serves ~16 months of history, Vercel ~12 months on the current Pro plan —
# so a missed month is recoverable on both sides for a while, but capture on
# schedule anyway: the pairing discipline exists for comparability.
#
# Both scripts default their window end to today-3 (GSC data lags 2-3 days),
# so bare same-day paired runs cover the same window and produce name-linked
# files. Explicit --since/--until on both is still preferred: it makes the
# capture reproducible and immune to a date rollover between the two runs.
# scripts/growth-read.sh runs the pair over the standard growth-read window
# and joins the two docs into weekly rows.
#
# OUT OF SCOPE: the Index Coverage report (indexed / not-indexed counts by
# reason) has no bulk public API — only the per-URL, quota-limited URL
# Inspection API. Index coverage stays a manual read in the GSC UI, recorded
# in the generated doc's "Page indexing (manual read)" slot; the 2026-08-17
# manual capture in docs/research/gsc-baseline-2026-08.md shows what to record.
#
# Usage:
#   scripts/gsc-snapshot.sh [--out DIR] [--days N] [--since DATE] [--until DATE] [--force]
#
#   --out DIR      Directory to write the snapshot into. Default: docs/research
#                  relative to the repo root. NOTE: docs/ is gitignored and is
#                  absent from fresh worktrees, so pass --out explicitly when
#                  running anywhere other than the main checkout.
#   --days N       Length of the trailing window in days. Default: 28.
#   --since DATE   Explicit window start (YYYY-MM-DD). Overrides --days.
#   --until DATE   Explicit window end (YYYY-MM-DD), inclusive. Default: three
#                  days before today (UTC) — GSC data lags 2-3 days (a 3-day
#                  lag was observed on the first real capture), so ending near
#                  today under-serves the tail. The generated doc reconciles
#                  the served range against the requested one either way.
#   --force        Overwrite an existing snapshot for this window (refused by
#                  default).
#
# Requires: bash, curl, jq, python3, and the gcloud CLI holding an Application
# Default Credential that includes the webmasters.readonly scope. The script
# prints TWO login commands on auth failure: a narrow webmasters.readonly one
# to try first, and a broad cloud-platform fallback (the only combination
# verified 2026-08-26) — see the scope note beside the token mint below.

set -euo pipefail

# --- Configuration ----------------------------------------------------------

# Overridable so the script can be pointed at another property without edits.
SITE="${GSC_SITE:-sc-domain:psychichomily.com}"
# ADC user credentials must name a quota project or the API 403s with
# SERVICE_DISABLED for the OAuth client's own project (verified 2026-08-26).
QUOTA_PROJECT="${GSC_QUOTA_PROJECT:-psychic-homily}"
API_BASE="${GSC_API:-https://searchconsole.googleapis.com/webmasters/v3}"

# Fetch limits are the API's per-request maximum, deliberately decoupled from
# the display caps below. The API sorts rows by clicks DESCENDING and breaks
# ties ALPHABETICALLY, so a small fetch is an alphabet accident, not a
# ranking: zero-click rows all sit at the tail and get cut mid-letter, and
# the low-click tie blocks of the queries/pages tables get cut the same way.
# Fetching at the cap keeps membership complete only while the window stays
# under 25000 rows per dimension — a cap hit is detected after each fetch and
# stamped into the doc rather than silently dropping the tail. The
# full-window fetches are not paginated; the per-week fetches (breadth and
# the query-row split) page through every row with startRow (fetch_all_rows).
QUERY_FETCH_LIMIT=25000
PAGE_FETCH_LIMIT=25000
QUERY_TABLE_LIMIT=25
PAGE_TABLE_LIMIT=25
ZERO_CLICK_LIMIT=20
ZERO_CLICK_MIN_IMPRESSIONS=5
ZERO_CLICK_MAX_POSITION=11
# Query rows on a dated show page at this average position or better form the
# first group of the per-week query-row split (trap 9 in the doc says what the
# group is and why the threshold is a heuristic).
EVENTS_BOX_MAX_POSITION=1.5

WINDOW_DAYS=28
SINCE=""
UNTIL=""
OUT_DIR=""
FORCE=0

# --- Helpers ----------------------------------------------------------------

die() {
  printf 'gsc-snapshot: %s\n' "$1" >&2
  exit 1
}

usage() {
  cat <<'USAGE'
Capture a durable search-demand snapshot from the Google Search Console API.

Usage:
  scripts/gsc-snapshot.sh [--out DIR] [--days N] [--since DATE] [--until DATE] [--force]

  --out DIR      Directory to write the snapshot into. Default: docs/research
                 relative to the repo root. docs/ is gitignored and absent from
                 fresh worktrees, so pass this explicitly outside the main
                 checkout.
  --days N       Length of the trailing window in days. Default: 28.
  --since DATE   Explicit window start (YYYY-MM-DD). Overrides --days.
  --until DATE   Explicit window end (YYYY-MM-DD), inclusive. Default: three
                 days before today (UTC), because GSC data lags 2-3 days —
                 matching traffic-snapshot.sh's default, so bare paired runs
                 cover the same window. Explicit dates on both are still
                 preferred for reproducibility.
  --force        Overwrite an existing snapshot for this window. Refused by
                 default, because the generated doc carries hand-written
                 analysis.

Requires curl, jq, python3, and a gcloud Application Default Credential that
includes the webmasters.readonly scope. On auth failure the script prints a
narrow webmasters.readonly login to try first and a broad cloud-platform
fallback (the only combination verified so far) — see the scope note in the
script.
USAGE
}

# The final stdout line is this script's machine-readable contract (the path it
# wrote), so usage text on the error path must go to stderr or a caller doing
# `path="$(gsc-snapshot.sh --typo)"` captures the whole help block as a path.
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
  # pass validation and then flow verbatim into the request body and the doc's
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

# complete_weeks <since> <until>
#
# Prints "<monday> TAB <sunday>" for every Monday-to-Sunday week that lies
# entirely inside <since>..<until>, oldest first, and nothing when none does.
complete_weeks() {
  python3 -c '
import datetime, sys
start = datetime.date.fromisoformat(sys.argv[1])
end = datetime.date.fromisoformat(sys.argv[2])
monday = start + datetime.timedelta(days=(7 - start.weekday()) % 7)
sunday = monday + datetime.timedelta(days=6)
while sunday <= end:
    print(f"{monday}\t{sunday}")
    monday += datetime.timedelta(days=7)
    sunday += datetime.timedelta(days=7)
' "$1" "$2"
}

# find_prior_queue <dir> <since> <until>
#
# Prints "<file> TAB <since> TAB <until> TAB <overlap-days>" for the most recent
# window-keyed zero-click queue in <dir> with the same window length as
# <since>..<until> that ends before <until>, or nothing when there is none.
# Same length only: the impressions threshold means different things over
# windows of different lengths.
find_prior_queue() {
  python3 -c '
import datetime, os, re, sys
directory, since, until = sys.argv[1:4]
start = datetime.date.fromisoformat(since)
end = datetime.date.fromisoformat(until)
pattern = re.compile(r"gsc-zero-click-([0-9]{4}-[0-9]{2}-[0-9]{2})_([0-9]{4}-[0-9]{2}-[0-9]{2})\.tsv")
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

# queue_meta <since> <until>
#
# The first line of the zero-click queue file for that window, up to the
# served_days field the writer appends. A prior queue file is read only when
# its first line starts with queue_meta for the window in its filename, so a
# renamed file, another property, or a changed filter is never diffed. The
# version names the cell format and membership rule (esc, pos1, pair_key,
# zero_click, the column set); a change to any of them bumps it, so older
# files stop matching instead of producing false new or dropped pairs.
# find_prior_capture in traffic-snapshot.sh applies the same selection rule as
# find_prior_queue; the two change together.
queue_meta() {
  printf '# gsc-zero-click v1 window=%s_%s site=%s min_impressions=%s max_position=%s doc=gsc-snapshot-%s_%s.md' \
    "$1" "$2" "$SITE" "$ZERO_CLICK_MIN_IMPRESSIONS" "$ZERO_CLICK_MAX_POSITION" "$1" "$2"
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
    *) printf 'gsc-snapshot: unknown argument %s\n\n' "$1" >&2; usage_and_exit 1 ;;
  esac
done

command -v curl    >/dev/null 2>&1 || die "curl is required"
command -v jq      >/dev/null 2>&1 || die "jq is required"
command -v python3 >/dev/null 2>&1 || die "python3 is required"

# The brew cask installs gcloud outside the default PATH; check its home before
# giving up so a fresh shell that hasn't re-sourced ~/.zshrc still works.
GCLOUD="$(command -v gcloud || true)"
if [ -z "$GCLOUD" ] && [ -x /opt/homebrew/share/google-cloud-sdk/bin/gcloud ]; then
  GCLOUD=/opt/homebrew/share/google-cloud-sdk/bin/gcloud
fi
[ -n "$GCLOUD" ] || die "gcloud CLI not found. Install: brew install --cask google-cloud-sdk"

# Pin the API base to Google's own hosts over HTTPS: the bearer token is
# attached to every request, so a stray override (typo, inherited env in an
# agent-dispatch repo) would otherwise ship the credential in cleartext or to
# an arbitrary host — silently, since the script would just report an HTTP
# error. This deliberately sacrifices mock-server overrides; unit-test the jq
# and shell fragments instead.
case "$API_BASE" in
  https://searchconsole.googleapis.com/*|https://www.googleapis.com/*) ;;
  *) die "GSC_API must be an https:// googleapis.com endpoint (got: ${API_BASE})" ;;
esac

case "$WINDOW_DAYS" in
  ''|*[!0-9]*) die "--days must be a positive integer, got '$WINDOW_DAYS'" ;;
esac
# Normalize before any $(( )) sees it: a leading zero ("08") would otherwise
# be read as octal — an arithmetic error, or a silently smaller window.
WINDOW_DAYS=$((10#$WINDOW_DAYS))
[ "$WINDOW_DAYS" -gt 0 ] || die "--days must be greater than zero"

# GSC data lags 2-3 days behind real time (a 3-day lag was observed on the
# first real capture); default the window end to three days ago so the tail
# of the daily series is real data. This is best effort — the generated doc
# reconciles the served range against the requested one regardless.
if [ -z "$UNTIL" ]; then
  UNTIL="$(shift_date "$(date -u +%Y-%m-%d)" -3)"
fi
require_iso_date "$UNTIL" "--until"

if [ -n "$SINCE" ]; then
  require_iso_date "$SINCE" "--since"
else
  SINCE="$(shift_date "$UNTIL" "-$((WINDOW_DAYS - 1))")"
fi

# Recompute the span from the resolved dates rather than trusting --days, which
# is meaningless once --since is given explicitly.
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

CAPTURED_ON="$(date -u +%Y-%m-%d)"
# Keyed on the WINDOW, not the capture date: the header advertises multi-month
# backfill (the API serves ~16 months), and several same-day backfill runs
# would otherwise collide on one filename — with --force then silently
# overwriting a DIFFERENT window's snapshot and its hand-written analysis.
DOC_NAME="gsc-snapshot-${SINCE}_${UNTIL}.md"
# The full zero-click queue for the window, written beside the doc under the
# same window stem. Its first line (queue_meta) names the window, the filter,
# and this doc, so either file identifies its pair.
QUEUE_NAME="gsc-zero-click-${SINCE}_${UNTIL}.tsv"
QUEUE_HEADER="$(printf 'query\tpage\timpressions\tposition')"

# Early check so a mistaken re-run fails immediately instead of after the API
# calls; the publication step's `mv -n` is what actually closes the overwrite
# race.
for name in "$DOC_NAME" "$QUEUE_NAME"; do
  if [ -e "$OUT_DIR/$name" ] && [ "$FORCE" -ne 1 ]; then
    die "$OUT_DIR/$name already exists; move it or pass --force to overwrite"
  fi
done

# --- API access -------------------------------------------------------------

# Everything is staged in a scratch directory and moved into place only after
# every request has succeeded, so a mid-run API failure can never leave a
# half-written snapshot that later reads as a complete record.
WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/gsc-snapshot.XXXXXX")"
cleanup() { rm -rf "$WORK_DIR"; }
trap cleanup EXIT
QUEUE_PATH="$WORK_DIR/$QUEUE_NAME"

# Mint an access token from the Application Default Credential. This is the
# single auth touchpoint; every failure mode lands here, so the error message
# carries the exact re-auth command instead of a pointer to documentation.
#
# SCOPE NOTE: the 2026-08-26 verification granted BOTH cloud-platform (broad
# — full GCP authority for the signed-in account, not just Search Console)
# and webmasters.readonly, and that combination is known to pass the
# x-goog-user-project quota check. Whether webmasters.readonly ALONE would
# suffice has NOT been verified, so the auth guidance below suggests the
# narrow scope first and the broad one only as a fallback — whichever works,
# record the outcome here and close this open question. The login command
# OVERWRITES the machine-wide ADC file every Google client library reads. The
# weekly growth read job (scripts/growth-read-job.sh) needs that credential to
# stay, so the success path names the revoke command only for a machine
# without the job.
print_auth_help() {
  printf 'gsc-snapshot: (re)authenticate with (narrow read-only scope — try this first):\n' >&2
  printf 'gsc-snapshot:   gcloud auth application-default login --scopes=https://www.googleapis.com/auth/webmasters.readonly\n' >&2
  printf 'gsc-snapshot: if the API then 403s on the quota project, fall back to the broad variant:\n' >&2
  printf 'gsc-snapshot:   gcloud auth application-default login --scopes=https://www.googleapis.com/auth/cloud-platform,https://www.googleapis.com/auth/webmasters.readonly\n' >&2
  printf 'gsc-snapshot: the ADC is per-machine/per-user, not repo-local — worktrees inherit it; a new machine needs this one-time login.\n' >&2
}

if ! TOKEN="$("$GCLOUD" auth application-default print-access-token 2>"$WORK_DIR/token-err")"; then
  printf 'gsc-snapshot: could not mint an access token from the Application Default Credential.\n' >&2
  sed 's/^/gsc-snapshot:   /' "$WORK_DIR/token-err" >&2
  print_auth_help
  exit 1
fi

SITE_ENC="$(jq -rn --arg s "$SITE" '$s | @uri')"

# api_call <outfile> <method> <url-path> [json-body]
#
# Fails the whole script on any transport error, any non-200 status, or any
# response carrying an `error` object. Sends the quota project on every call —
# without it the API rejects ADC user credentials outright.
api_call() {
  local out_file method path body url status message
  out_file="$1"
  method="$2"
  path="$3"
  body="${4:-}"

  url="${API_BASE}/${path}"

  set -- -sS --max-time 60 -o "$out_file" -w '%{http_code}' \
    --proto '=https' --proto-redir '=https' \
    -X "$method" -H "x-goog-user-project: ${QUOTA_PROJECT}" -K -
  if [ -n "$body" ]; then
    set -- "$@" -H 'Content-Type: application/json' --data "$body"
  fi

  # The credential goes in over stdin as a curl config rather than as a -H
  # argument, which would expose it in `ps` output to every process on the box
  # for the life of the request.
  if ! status="$(printf 'header = "Authorization: Bearer %s"\n' "$TOKEN" \
      | curl "$@" "$url")"; then
    die "request to ${path} failed (curl transport error)"
  fi

  if [ "$status" != "200" ]; then
    message="$(jq -r '.error.message // "no error message in body"' "$out_file" 2>/dev/null \
      || echo "unparseable response body")"
    if [ "$status" = "401" ] || [ "$status" = "403" ]; then
      printf 'gsc-snapshot: %s returned HTTP %s: %s\n' "$path" "$status" "$message" >&2
      print_auth_help
      exit 1
    fi
    die "${path} returned HTTP ${status}: ${message}"
  fi

  if ! jq -e 'type == "object"' "$out_file" >/dev/null 2>&1; then
    die "${path} returned a non-JSON response"
  fi

  if jq -e 'has("error")' "$out_file" >/dev/null 2>&1; then
    message="$(jq -r '.error.message // "unspecified error"' "$out_file")"
    die "${path} returned an error payload: ${message}"
  fi
}

# search_query_range <outfile> <dimensions-json-or-empty> <row-limit> <start-date> <end-date> <start-row>
#
# startRow is sent only when it is above zero.
search_query_range() {
  local out_file dims limit start end start_row body
  out_file="$1"
  dims="$2"
  limit="$3"
  start="$4"
  end="$5"
  start_row="$6"
  body="$(jq -cn --arg s "$start" --arg u "$end" --argjson limit "$limit" \
    --argjson dims "${dims:-null}" --argjson start_row "$start_row" \
    '{startDate: $s, endDate: $u, rowLimit: $limit}
     + (if $dims then {dimensions: $dims} else {} end)
     + (if $start_row > 0 then {startRow: $start_row} else {} end)')"
  api_call "$out_file" POST "sites/${SITE_ENC}/searchAnalytics/query" "$body"
}

# search_query <outfile> <dimensions-json-or-empty> <row-limit>
#
# The first rows of the snapshot window.
search_query() {
  search_query_range "$1" "$2" "$3" "$SINCE" "$UNTIL" 0
}

# Upper bound only: endDate is inclusive, so the series has at most
# WINDOW_DAYS rows (the API omits unserved tail days rather than padding).
DAY_LIMIT=$WINDOW_DAYS

echo "gsc-snapshot: querying ${SINCE} → ${UNTIL} for ${SITE} ..." >&2

search_query "$WORK_DIR/totals.json"     ''                  1
search_query "$WORK_DIR/daily.json"      '["date"]'          "$DAY_LIMIT"
# Search Console has three device types, so a day has at most three rows.
search_query "$WORK_DIR/daily-device.json" '["date","device"]' "$((DAY_LIMIT * 3))"
search_query "$WORK_DIR/queries.json"    '["query"]'         "$QUERY_FETCH_LIMIT"
search_query "$WORK_DIR/query-page.json" '["query","page"]'  "$QUERY_FETCH_LIMIT"
search_query "$WORK_DIR/pages.json"      '["page"]'          "$PAGE_FETCH_LIMIT"
api_call     "$WORK_DIR/sitemaps.json" GET "sites/${SITE_ENC}/sitemaps"

row_count() { jq -r '(.rows // []) | length' "$1"; }

# fetch_all_rows <outfile> <dimensions-json> <row-limit> <start-date> <end-date>
#
# Every row for the dimensions and date range, however many there are:
# requests of <row-limit> rows advance startRow until a response comes back
# short, and the parts are concatenated in request order into one {rows: [...]}.
fetch_all_rows() {
  local out_file dims limit start end offset part
  local parts=()
  out_file="$1"
  dims="$2"
  limit="$3"
  start="$4"
  end="$5"
  offset=0
  while :; do
    part="${out_file%.json}.from-${offset}.json"
    search_query_range "$part" "$dims" "$limit" "$start" "$end" "$offset"
    parts+=("$part")
    if [ "$(row_count "$part")" -lt "$limit" ]; then
      break
    fi
    offset=$((offset + limit))
  done
  jq -s '{rows: (map(.rows // []) | add)}' "${parts[@]}" >"$out_file" \
    || die "could not combine the ${dims} rows for ${start} to ${end}"
}

# Breadth and the query-row split are measured per complete week so weeks
# compare like for like; a partial week at either end of the window is left
# out, not scaled.
complete_weeks "$SINCE" "$UNTIL" >"$WORK_DIR/weeks.tsv" \
  || die "could not list the complete weeks in the window"
echo "gsc-snapshot: per-week tables: $(wc -l <"$WORK_DIR/weeks.tsv" | tr -d ' ') complete week(s) in the window" >&2
while IFS=$'\t' read -r week_start week_end <&3; do
  fetch_all_rows "$WORK_DIR/breadth-${week_start}.json" '["page"]' "$PAGE_FETCH_LIMIT" "$week_start" "$week_end"
  fetch_all_rows "$WORK_DIR/query-split-${week_start}.json" '["query","page"]' "$QUERY_FETCH_LIMIT" "$week_start" "$week_end"
done 3<"$WORK_DIR/weeks.tsv"

# A response exactly at the requested cap means the tail was cut — and because
# rows arrive clicks-descending with an alphabetical tie-break, the retained
# tail is an ARBITRARY ALPHABETICAL SLICE of the zero/low-click block, not a
# ranking of it. Warn on stderr, stamp the doc, and record which fetches were
# capped so downstream sections can refuse to rank a biased sample.
TRUNCATION_NOTE=""
CAPPED_FETCHES=""
check_cap() {
  # $1 = file, $2 = human label, $3 = the row limit that was requested
  local n
  n="$(row_count "$1")"
  if [ "$n" -ge "$3" ]; then
    echo "gsc-snapshot: WARNING: the $2 fetch hit the API's $3-row cap; the retained low-click tail is an arbitrary alphabetical slice, not a ranking" >&2
    CAPPED_FETCHES="${CAPPED_FETCHES} $2"
    TRUNCATION_NOTE="${TRUNCATION_NOTE}> **⚠ The $2 fetch hit the API's $3-row per-request cap.** The rows kept below the clicked block are an arbitrary alphabetical slice — wrong rows, not just fewer rows. Treat the affected tables as biased samples.
"
  fi
}
check_cap "$WORK_DIR/queries.json"    "query"      "$QUERY_FETCH_LIMIT"
check_cap "$WORK_DIR/query-page.json" "query+page" "$QUERY_FETCH_LIMIT"
check_cap "$WORK_DIR/pages.json"      "page"       "$PAGE_FETCH_LIMIT"

QUERY_ROW_COUNT="$(row_count "$WORK_DIR/queries.json")"
QUERY_PAGE_ROW_COUNT="$(row_count "$WORK_DIR/query-page.json")"
PAGE_ROW_COUNT="$(row_count "$WORK_DIR/pages.json")"

# Displayed-row counts for the section headings: "top 25 of 12 fetched" reads
# as a defect, so show the smaller number when the fetch is under the cap.
min() { if [ "$1" -lt "$2" ]; then echo "$1"; else echo "$2"; fi; }
QUERY_SHOWN="$(min "$QUERY_TABLE_LIMIT" "$QUERY_ROW_COUNT")"
PAGE_SHOWN="$(min "$PAGE_TABLE_LIMIT" "$PAGE_ROW_COUNT")"

# --- Rendering --------------------------------------------------------------

# Every rendered fragment is computed into a variable BEFORE the document is
# assembled, each guarded by `|| die`. Doing this inline in the heredoc instead
# would silently swallow failures: `set -e` does not propagate out of a command
# substitution, so a broken jq filter would emit an empty table and still exit
# zero, producing a partial snapshot that reads as a complete record.

# Cell hygiene, shared by every renderer below via JQ_DEFS: queries are
# arbitrary user-typed strings from the public internet. esc neutralizes the
# three things that corrupt or spoof a markdown table row — control and
# invisible-format characters incl. bidi overrides (row splitting, visual
# spoofing), backslashes (a "\|" payload would otherwise eat the pipe escape
# and split the cell — doubling keeps every pipe behind an odd backslash
# run; exact round-trip is unreachable, so rendered cells may show doubled
# backslashes and the doc's provenance trap says so), and literal pipes
# (column shifting). code always fences the cell, sizing the fence one
# backtick longer than the longest backtick run in the payload (CommonMark),
# so there is no unfenced fallback for a string an outsider crafted.
#
# metrics(): clicks, impressions, CTR, position — the four columns of every
# metric table. CTR arrives as a 0-1 fraction — multiply out explicitly (a
# formatting slip here already produced nonsense CTRs once during the
# 2026-08-26 credential verification). ONE definition on purpose: parallel
# copies of this formula would drift on the next format fix.
#
# unesc inverts esc's backslash and pipe escapes. A string s is esc output
# exactly when (s | unesc | esc) == s, which is how a queue file read back from
# disk is validated before any of its cells are rendered.
#
# pos1 is the one-decimal position every table and the queue file print;
# page_cell is the rendered Page column (property origin stripped, fenced).
#
# pair_key: the identity of a (query, page) pair across windows, built from the
# escaped cells because that is the form the queue file stores.
#
# zero_click($min; $maxpos): the qualifying zero-click (query, page) rows of a
# query+page response, impressions-descending with the API order as the
# tie-break, first row kept per pair_key. The count, the doc table, the queue
# file, and the diff all read this one definition, so they cannot disagree on
# membership or order. queue_row is the doc-table row for one of them.
#
# slug_date: the date of a /shows/YYYY-MM-DD-... path when it is a real
# calendar day, else null. A page with one is a dated show page.
#
# page_family($week_start; $week_end): the breadth family of one page URL,
# read from its path alone (any host). A dated show page is placed before, in,
# or after the week by its slug_date; a /shows/ slug whose date is not a real
# day falls through to the path rules. The
# family labels say "window" for the week; family_prefixes lists the route
# families matched by path prefix. breadth_by_family groups a page response by
# page_family, counting only rows with at least one impression, and orders the
# families by impressions, then label. weighted_position_cell is the Position
# cell of one family or of a week's total.
#
# query_row_split($maxpos): the rows with at least one impression of a
# query+page response, in two groups: rows whose page is a dated show page at
# average position $maxpos or better, then every other row. Each group carries
# its row count, distinct page URLs, impressions and clicks. Only counts leave
# this definition, so no query cell reaches the doc. ctr_cell is a group's CTR.
#
# pct2 is a 0-1 fraction as a two-decimal percentage, for the CTR cells of
# metrics() and ctr_cell.
#
# week_opening($title; $daily; $ws; $we): the "### <title> <monday>" heading
# of one week's subsection, and a flag when the daily series holds fewer than
# seven of its days (the API omits unserved days, so a short week reads as a
# fall). Each per-week section passes its own title so headings stay unique.
JQ_DEFS='
  def esc: tostring
    | gsub("[[:cntrl:]\u200b-\u200f\u2028\u2029\u202a-\u202e\u2066-\u2069\ufeff]"; " ")
    | gsub("\\\\"; "\\\\")
    | gsub("\\|"; "\\|");
  def unesc: gsub("\\\\(?<c>[\\\\|])"; .c);
  def code: esc | . as $s
    | ([ $s | match("`+"; "g").string | length ] | (max // 0) + 1) as $n
    | ("`" * $n) as $fence
    | (if $n > 1 then " " else "" end) as $pad
    | $fence + $pad + $s + $pad + $fence;
  def pos1: (. * 10 | round) / 10;
  def pct2: (. * 10000 | round) / 100;
  def page_cell: sub($ENV.STRIP_RE; ""; "i") | code;
  def metrics(r):
    if r.clicks == 0 and r.impressions == 0
    then "0 | 0 | — | —"
    else "\(r.clicks) | \(r.impressions) | \(r.ctr | pct2)% | \(r.position | pos1)"
    end;
  def key_of($query; $page): $query + "\t" + $page;
  def pair_key: key_of(.keys[0] | esc; .keys[1] | esc);
  def first_by_pair_key:
    reduce .[] as $row ({seen: {}, out: []};
      ($row | pair_key) as $k
      | if .seen[$k] then . else .seen[$k] = true | .out += [$row] end)
    | .out;
  def zero_click($min; $maxpos):
    [(.rows // [])[] | select(.clicks == 0 and .position < $maxpos and .impressions >= $min)]
    | sort_by(-.impressions)
    | first_by_pair_key;
  def queue_row: "| \(.keys[0] | code) | \(.keys[1] | page_cell) | \(.impressions) | \(.position | pos1) |";
  def page_path: ([capture("^[^:/?#]+://[^/?#]*(?<path>[^?#]*)").path] | first) // sub("[?#].*$"; "");
  def valid_iso_date: . as $d
    | (try (strptime("%Y-%m-%d") | mktime | strftime("%Y-%m-%d")) catch null)
    | select(. == $d);
  def family_prefixes: "/artists/", "/venues/", "/releases/", "/labels/", "/scenes/", "/collections/", "/festivals/", "/radio";
  def slug_date: [capture("^/shows/(?<date>[0-9]{4}-[0-9]{2}-[0-9]{2})-").date | valid_iso_date] | first;
  def page_family($week_start; $week_end):
    page_path as $path
    | ($path | slug_date) as $date
    | if $date != null then
        if $date < $week_start then "show: dated BEFORE window"
        elif $date <= $week_end then "show: dated IN window"
        else "show: dated AFTER window"
        end
      elif ($path | test("^/shows/[0-9]+$")) then "show: numeric id"
      elif ($path | test("^/shows/[0-9]{4}/[0-9]{2}(/[0-9]{2})?$")) then "shows calendar YYYY/MM(/DD)"
      else
        ([family_prefixes | select(. as $prefix | $path | startswith($prefix))] | first)
        // (if $path == "/" then "/"
            elif ($path[1:] | contains("/")) then "other: " + ($path | split("/")[1])
            else "other: " + $path
            end)
      end;
  def breadth_by_family($week_start; $week_end):
    [(.rows // [])[] | select(.impressions > 0)
      | {family: (.keys[0] | page_family($week_start; $week_end)), clicks, impressions, position}]
    | group_by(.family)
    | map({family: .[0].family, pages: length,
           clicks: (map(.clicks) | add),
           impressions: (map(.impressions) | add),
           weighted_position: (map(.position * .impressions) | add)})
    | sort_by([-.impressions, .family]);
  def weighted_position_cell: .weighted_position / .impressions | pos1;
  def breadth_row: "| \(.family | code) | \(.pages) | \(.clicks) | \(.impressions) | \(weighted_position_cell) |";
  def query_row_split($maxpos):
    [(.rows // [])[] | select(.impressions > 0)
      | {page: .keys[1], clicks, impressions,
         first_group: (.position <= $maxpos and (.keys[1] | page_path | slug_date) != null)}] as $rows
    | [true, false]
    | map(. as $group | [$rows[] | select(.first_group == $group)]
        | {rows: length, pages: (map(.page) | unique | length),
           impressions: (map(.impressions) | add // 0), clicks: (map(.clicks) | add // 0)});
  def ctr_cell: if .impressions == 0 then "n/a" else "\(.clicks / .impressions | pct2)%" end;
  def week_opening($title; $daily; $ws; $we):
    ([($daily[0].rows // [])[] | select(.keys[0] >= $ws and .keys[0] <= $we)] | length) as $served
    | "### \($title) \($ws) (Monday \($ws) to Sunday \($we))",
      "",
      (if $served < 7 then "**Only \($served) of the 7 days in this week were served (see the Coverage line); do not compare it with a full week.**", "" else empty end);
'

render_metric_table() {
  # $1 = file, $2 = jq expression mapping a row to its display cell,
  # $3 = optional row cap (omit or 0 = all rows), $4 = "ranked" to re-sort by
  #      clicks then impressions before slicing. The API's own order breaks
  #      click ties ALPHABETICALLY, so slicing it directly turns a "top N"
  #      table into an alphabet accident past the first few rows; ranked
  #      re-sorting makes the tie-break meaningful. The daily series must
  #      NOT be ranked — it is date-ordered.
  local order='.'
  if [ "${4:-}" = "ranked" ]; then
    order='sort_by([-.clicks, -.impressions])'
  fi
  jq -r --argjson limit "${3:-0}" "$JQ_DEFS"'
    (.rows // []) | '"$order"'
    | (if $limit > 0 then .[:$limit] else . end)
    | if length == 0 then "| _no data in this window_ | | | | |"
      else (.[] | "| " + ('"$2"') + " | " + metrics(.) + " |")
      end
  ' "$1"
}

# render_mobile_daily <device-file> <daily-file>
#
# The MOBILE rows of a date+device response, one row per day the daily series
# serves. The API sends no row for a device nobody used that day, so a served
# day without a mobile row is a zero only when the day has another device's row
# or no impressions at all; otherwise the breakdown lacks the day and it is
# left out.
render_mobile_daily() {
  jq -r --slurpfile daily "$2" '
    (.rows // []) as $rows
    | [($daily[0].rows // [])[]
        | .keys[0] as $day
        | [$rows[] | select(.keys[0] == $day)] as $of_day
        | select(($of_day | length) > 0 or .impressions == 0)
        | ([$of_day[] | select(.keys[1] == "MOBILE")] | first // {clicks: 0, impressions: 0}) as $mobile
        | "| \($day) | \($mobile.clicks) | \($mobile.impressions) |"]
    | if length == 0 then "| _no data in this window_ | | |" else .[] end
  ' "$1"
}

# render_breadth_week <file> <daily-file> <monday> <sunday>
#
# One week's breadth subsection: a totals line and the family table. A week
# with fewer than seven days in the daily series is flagged, because the API
# omits unserved days and a short week reads as a fall in breadth.
render_breadth_week() {
  jq -r --slurpfile daily "$2" --arg ws "$3" --arg we "$4" "$JQ_DEFS"'
    breadth_by_family($ws; $we) as $families
    | ($families | reduce .[] as $f ({pages: 0, clicks: 0, impressions: 0, weighted_position: 0};
        .pages += $f.pages | .clicks += $f.clicks | .impressions += $f.impressions
        | .weighted_position += $f.weighted_position)) as $total
    | week_opening("Week of"; $daily; $ws; $we),
      "\($total.pages) pages with impressions · \($total.clicks) clicks · \($total.impressions) impressions"
        + (if $total.impressions > 0 then " · impression-weighted position \($total | weighted_position_cell)" else "" end),
      "",
      "| Family | Pages | Clicks | Impressions | Position |",
      "| --- | ---: | ---: | ---: | ---: |",
      (if ($families | length) == 0 then "| _no pages with impressions in this week_ | | | | |"
       else ($families[] | breadth_row)
       end)
  ' "$1"
}

# render_query_split_week <file> <daily-file> <monday> <sunday>
#
# One week's query-row split subsection: the two groups of query_row_split
# under the same week_opening as render_breadth_week.
render_query_split_week() {
  jq -r --slurpfile daily "$2" --arg ws "$3" --arg we "$4" \
    --argjson maxpos "$EVENTS_BOX_MAX_POSITION" "$JQ_DEFS"'
    query_row_split($maxpos) as [$first, $rest]
    | def group_row($label): "| \($label) | \(.rows) | \(.pages) | \(.impressions) | \(.clicks) | \(ctr_cell) |";
      week_opening("Query rows, week of"; $daily; $ws; $we),
      "| Query rows | Rows | Pages | Impressions | Clicks | CTR |",
      "| --- | ---: | ---: | ---: | ---: | ---: |",
      ($first | group_row("Rows on dated show pages at average position \($maxpos) or better")),
      ($rest | group_row("Everything else"))
  ' "$1"
}

# write_zero_click_queue <outfile>
#
# Every qualifying zero-click pair, in zero_click order, as TSV under the
# queue_meta line and the column header. esc maps tabs and newlines to spaces,
# so a cell can never split a row or a column.
write_zero_click_queue() {
  jq -r --argjson min "$ZERO_CLICK_MIN_IMPRESSIONS" --argjson maxpos "$ZERO_CLICK_MAX_POSITION" \
    --arg meta "$(queue_meta "$SINCE" "$UNTIL") served_days=${SERVED_ROWS}" --arg header "$QUEUE_HEADER" "$JQ_DEFS"'
    $meta, $header,
    (zero_click($min; $maxpos)[]
      | [(.keys[0] | esc), (.keys[1] | esc), (.impressions | tostring), (.position | pos1 | tostring)]
      | join("\t"))
  ' "$WORK_DIR/query-page.json" >"$1"
}

# render_zero_click_diff
#
# Prints the body of the diff section: this window's zero-click queue against
# the most recent same-length queue file in OUT_DIR. Every prior pair lands in
# exactly one of still queued, now clicked (at least one click this window), or
# no longer qualifying; every current pair is still queued or new. A missing,
# unreadable, or malformed prior file prints a note saying so instead of a diff.
render_zero_click_diff() {
  local prior prior_file prior_since prior_until prior_overlap prior_note
  prior="$(find_prior_queue "$OUT_DIR" "$SINCE" "$UNTIL")" || return 1
  if [ -z "$prior" ]; then
    printf '%s\n' "Prior capture: none found alongside this file (no ${WINDOW_DAYS}-day \`gsc-zero-click-<since>_<until>.tsv\` ending before ${UNTIL}), so there is no diff."
    return 0
  fi
  IFS=$'\t' read -r prior_file prior_since prior_until prior_overlap <<<"$prior"
  if [ ! -f "$OUT_DIR/$prior_file" ] || [ ! -r "$OUT_DIR/$prior_file" ]; then
    printf '%s\n' "Prior capture: \`${prior_file}\` was found but is not a readable file, so there is no diff."
    return 0
  fi
  # A queue file is a complete capture only beside its own doc: publication
  # writes the queue first, so a queue without its doc is a run that failed.
  if [ ! -f "$OUT_DIR/gsc-snapshot-${prior_since}_${prior_until}.md" ]; then
    printf '%s\n' "Prior capture: \`${prior_file}\` was found without its doc \`gsc-snapshot-${prior_since}_${prior_until}.md\`, so there is no diff."
    return 0
  fi

  # Parse and validate the prior file as a whole before any of it is used:
  # the result is {rows: [...]} or {error: "<reason>"}, never a partial read.
  jq -n --rawfile tsv "$OUT_DIR/$prior_file" \
    --arg meta "$(queue_meta "$prior_since" "$prior_until")" --arg header "$QUEUE_HEADER" "$JQ_DEFS"'
    ($tsv | rtrimstr("\n") | split("\n")) as $lines
    | ($meta + " served_days=") as $meta_prefix
    | if ($lines[0] | type) != "string"
        or ($lines[0] | startswith($meta_prefix) | not)
        or ($lines[0] | ltrimstr($meta_prefix) | test("^[0-9]+$") | not) then
        {error: "its first line does not name its own window, this property, and the current zero-click filter"}
      elif $lines[1] != $header then
        {error: "its column header is missing or different"}
      else
        [$lines[2:][] | split("\t")] as $rows
        | if any($rows[];
              length != 4
              or (.[0] | unesc | esc) != .[0]
              or (.[1] | unesc | esc) != .[1]
              or (.[2] | test("^[0-9]+$") | not)
              or (.[3] | test("^[0-9]+(\\.[0-9]+)?$") | not))
          then {error: "it has a row that is not four escaped cells"}
          elif ($rows | map(key_of(.[0]; .[1])) | unique | length) != ($rows | length)
          then {error: "it lists a (query, page) pair twice"}
          else {
            served_days: ($lines[0] | ltrimstr($meta_prefix) | tonumber),
            rows: [$rows[] | {query: .[0], page: .[1], impressions: (.[2] | tonumber), position: (.[3] | tonumber)}]
          }
          end
      end
  ' >"$WORK_DIR/prior-queue.json" || return 1

  if jq -e 'has("error")' "$WORK_DIR/prior-queue.json" >/dev/null; then
    printf 'Prior capture: `%s` was found but not read (%s), so there is no diff.\n' \
      "$prior_file" "$(jq -r '.error' "$WORK_DIR/prior-queue.json")"
    return 0
  fi

  prior_note="Prior capture: \`${prior_file}\`."
  if [ "$prior_overlap" -gt 0 ]; then
    prior_note="${prior_note} It overlaps this window by ${prior_overlap} days, so impressions from those days count on both sides."
  fi

  # Served days sit beside the counts because a window short on served days
  # (the lag tail) pushes pairs under the impressions threshold on its own.
  jq -r --slurpfile prior "$WORK_DIR/prior-queue.json" --arg note "$prior_note" \
    --argjson served "$SERVED_ROWS" --argjson days "$WINDOW_DAYS" \
    --argjson min "$ZERO_CLICK_MIN_IMPRESSIONS" --argjson maxpos "$ZERO_CLICK_MAX_POSITION" "$JQ_DEFS"'
    def table_rows($empty; row): if length == 0 then $empty else (.[] | row) end;
    ((.rows // []) | sort_by(-.impressions) | first_by_pair_key | map({key: pair_key, value: .}) | from_entries) as $fetched
    | (zero_click($min; $maxpos) | map({key: pair_key, row: .})) as $current
    | ($prior[0].rows | map({key: key_of(.query; .page), row: .})) as $previous
    | ($current | map({key, value: true}) | from_entries) as $in_current
    | ($previous | map({key, value: true}) | from_entries) as $in_previous
    | [$current[] | select($in_previous[.key] | not)] as $new
    | [$previous[] | select(($in_current[.key] | not) and (($fetched[.key].clicks // 0) > 0))] as $clicked
    | [$previous[] | select(($in_current[.key] | not) and (($fetched[.key].clicks // 0) == 0))] as $gone
    | (($current | length) - ($new | length)) as $kept
    | $note,
      "",
      "Served days: this window \($served) of \($days), prior capture \($prior[0].served_days) of \($days).",
      "",
      "Prior queue \($previous | length) pairs, this queue \($current | length): \($new | length) new, \($kept) still queued, \($clicked | length) now clicked, \($gone | length) no longer qualifying.",
      "",
      "Pairs match on their escaped query and page cells (trap 5). A pair in Now clicked got at least one click in this window, which is evidence, not proof, that a title or snippet change worked. Search Console omits anonymized (rare) queries, so a pair missing from this window did not necessarily lose all impressions.",
      "",
      "### Now clicked (\($clicked | length))",
      "",
      "| Query | Page | Clicks | Impressions | Position |",
      "| --- | --- | ---: | ---: | ---: |",
      ([$clicked[] | $fetched[.key]]
        | sort_by([-.clicks, -.impressions])
        | table_rows("| _none_ | | | | |";
            "| \(.keys[0] | code) | \(.keys[1] | page_cell) | \(.clicks) | \(.impressions) | \(.position | pos1) |")),
      "",
      "### New this window (\($new | length))",
      "",
      "| Query | Page | Impressions | Position |",
      "| --- | --- | ---: | ---: |",
      ([$new[] | .row] | table_rows("| _none_ | | | |"; queue_row)),
      "",
      "### No longer qualifying (\($gone | length))",
      "",
      "| Query | Page | Prior impressions | This window |",
      "| --- | --- | ---: | --- |",
      ($gone
        | table_rows("| _none_ | | | |";
            $fetched[.key] as $now
            | "| \(.row.query | unesc | code) | \(.row.page | unesc | page_cell) | \(.row.impressions) | \(if $now == null then "not in the fetch for this window" else "\($now.impressions) impression\(if $now.impressions == 1 then "" else "s" end), position \($now.position | pos1)" end) |"))
  ' "$WORK_DIR/query-page.json"
}

TOTAL_CLICKS="$(jq -re '(.rows // []) | (.[0].clicks // 0)' "$WORK_DIR/totals.json")" \
  || die "could not read the clicks total from the API response"
TOTAL_IMPRESSIONS="$(jq -re '(.rows // []) | (.[0].impressions // 0)' "$WORK_DIR/totals.json")" \
  || die "could not read the impressions total from the API response"
# Same zero-activity guard as metrics(): CTR over zero impressions is
# undefined and position 0 is not a possible SERP rank, so an all-zero
# window (a quiet backfilled month) renders "—", matching the daily table.
TOTAL_CTR="$(jq -re '(.rows // []) | if ((.[0].impressions // 0) == 0) then "—" else "\(((.[0].ctr // 0) * 10000 | round) / 100)" end' "$WORK_DIR/totals.json")" \
  || die "could not read the CTR total from the API response"
TOTAL_POSITION="$(jq -re '(.rows // []) | if ((.[0].impressions // 0) == 0) then "—" else "\(((.[0].position // 0) * 10 | round) / 10)" end' "$WORK_DIR/totals.json")" \
  || die "could not read the position total from the API response"

# The Search Analytics API does not echo the window it resolved (unlike the
# Vercel API), so coverage must be derived from the daily series itself. Row
# PRESENCE is the served-ness signal: the API OMITS unserved tail days
# (observed live: a 28-day request returned 26 rows, the two lag days simply
# absent) and EMITS zero rows for served days with no recorded activity (the
# pre-ramp week renders as genuine zeros). Do NOT filter on metric values
# here — a quiet backfilled month is all-zero rows and still fully served,
# and filtering would make the doc falsely claim the API served nothing.
LAST_SERVED_DAY="$(jq -re '(.rows // []) | map(.keys[0]) | max // "none"' "$WORK_DIR/daily.json")" \
  || die "could not read the daily series"
SERVED_ROWS="$(row_count "$WORK_DIR/daily.json")"
ACTIVE_DAYS="$(jq -re '(.rows // []) | map(select(.clicks > 0 or .impressions > 0)) | length' "$WORK_DIR/daily.json")" \
  || die "could not count active days in the daily series"

# Reconcile the served range against the requested one IN the doc, next to the
# totals, rather than leaving the reader to notice a short daily series. The
# first real capture shipped a 28-day header over 25 served days and its
# hand-written analysis quoted the totals as 28-day figures — this line exists
# so that cannot happen silently again. ISO dates compare lexicographically.
COVERAGE_LINE="Coverage: ${SERVED_ROWS} of the ${WINDOW_DAYS} requested days were served; ${ACTIVE_DAYS} of those show activity."
if [ "$LAST_SERVED_DAY" = "none" ]; then
  COVERAGE_LINE="**Coverage: the API returned no daily rows for this window.**"
  echo "gsc-snapshot: WARNING: no daily rows returned for ${SINCE} → ${UNTIL}" >&2
elif [ "$SERVED_ROWS" -lt "$WINDOW_DAYS" ] || [ "$LAST_SERVED_DAY" \< "$UNTIL" ]; then
  COVERAGE_LINE="**Coverage: ${SERVED_ROWS} of the ${WINDOW_DAYS} requested days were served (series ends ${LAST_SERVED_DAY}); ${ACTIVE_DAYS} served days show activity.** Days absent from the series were not served by the API (typically the recent lag tail) — totals cover served days only; do not quote them as ${WINDOW_DAYS}-day figures."
  echo "gsc-snapshot: WARNING: ${SERVED_ROWS}/${WINDOW_DAYS} days served; series ends ${LAST_SERVED_DAY} (requested ${UNTIL})" >&2
fi

# Page URLs come back absolute; strip the property's own origin for
# readability but leave foreign origins intact so they stay visible. The
# pattern is derived from $SITE (not hardcoded) so the GSC_SITE override keeps
# working: an sc-domain property covers every subdomain and both schemes,
# hence the permissive host prefix; a url-prefix property strips itself only.
if [ "${SITE#sc-domain:}" != "$SITE" ]; then
  ESCAPED="$(printf '%s' "${SITE#sc-domain:}" | sed 's/[][\.*^$()+?{|]/\\&/g')"
  STRIP_RE="^https?://([a-z0-9-]+\\.)*${ESCAPED}"
else
  # url-prefix siteUrl values carry a trailing slash; strip it before escaping
  # so page paths keep their leading "/" after the sub().
  ESCAPED="$(printf '%s' "${SITE%/}" | sed 's/[][\.*^$()+?{|]/\\&/g')"
  STRIP_RE="^${ESCAPED}"
fi
export STRIP_RE

TBL_DAILY="$(render_metric_table "$WORK_DIR/daily.json" '(.keys[0] | esc)')" \
  || die "failed to render the daily series"
TBL_DAILY_MOBILE="$(render_mobile_daily "$WORK_DIR/daily-device.json" "$WORK_DIR/daily.json")" \
  || die "failed to render the mobile daily series"

TBL_QUERIES="$(render_metric_table "$WORK_DIR/queries.json" '(.keys[0] | code)' "$QUERY_TABLE_LIMIT" ranked)" \
  || die "failed to render the top-queries table"

TBL_PAGES="$(render_metric_table "$WORK_DIR/pages.json" '(.keys[0] | page_cell)' "$PAGE_TABLE_LIMIT" ranked)" \
  || die "failed to render the top-pages table"

# Zero-click demand: (query, page) pairs with impressions, no clicks, and an
# average position under the page-one threshold. The query+page granularity
# names the URL whose title/snippet needs the work — a query ranking with two
# URLs appears twice. If the query+page fetch was capped, an impressions
# ranking of the retained rows would be an alphabet artifact (the cap cuts
# the clicks-descending tail mid-alphabet), so refuse to render one at all.
#
# The same refusal covers the full queue file and the diff against the prior
# capture: a capped fetch has incomplete pair membership, so the file would
# read as complete and the diff would report false drops and conversions.
case "$CAPPED_FETCHES" in
  *" query+page"*)
    ZERO_CLICK_QUALIFYING="unknown"
    ZERO_CLICK_HEADING="## Zero-click queries (UNAVAILABLE — the query+page fetch hit the API row cap)"
    TBL_ZERO_CLICK="| _unavailable: the query+page fetch hit the API row cap, so an impressions ranking of zero-click rows would be an alphabet artifact — see the cap warning above_ | | | |"
    ZERO_CLICK_QUEUE_NOTE="Full queue: not written, because the query+page fetch hit the API row cap (see the cap warning above)."
    ZERO_CLICK_DIFF="_Unavailable: the query+page fetch hit the API row cap, so pair membership for this window is incomplete and a diff would report false drops and false conversions._"
    ;;
  *)
    ZERO_CLICK_QUALIFYING="$(jq -re --argjson min "$ZERO_CLICK_MIN_IMPRESSIONS" --argjson maxpos "$ZERO_CLICK_MAX_POSITION" "$JQ_DEFS"'
      zero_click($min; $maxpos) | length
    ' "$WORK_DIR/query-page.json")" || die "failed to count zero-click rows"
    TBL_ZERO_CLICK="$(jq -r --argjson min "$ZERO_CLICK_MIN_IMPRESSIONS" --argjson maxpos "$ZERO_CLICK_MAX_POSITION" --argjson limit "$ZERO_CLICK_LIMIT" "$JQ_DEFS"'
      zero_click($min; $maxpos)
      | if length == 0 then "| _none above the impression threshold_ | | | |"
        else (.[:$limit][] | queue_row)
        end
    ' "$WORK_DIR/query-page.json")" || die "failed to render the zero-click table"
    write_zero_click_queue "$QUEUE_PATH" || die "failed to write the zero-click queue file"
    ZERO_CLICK_QUEUE_NOTE="Full queue: all ${ZERO_CLICK_QUALIFYING} qualifying pairs, in the order above, are in \`${QUEUE_NAME}\` alongside this file: tab-separated after a metadata line and a column header, pages as full URLs, every cell escaped as in trap 5. Its query cells are untrusted search strings that can start with =, +, - or @, so open it as plain text, not in a spreadsheet that evaluates formulas."
    ZERO_CLICK_DIFF="$(render_zero_click_diff)" || die "failed to render the zero-click diff"
    ;;
esac
if [ "$ZERO_CLICK_QUALIFYING" != "unknown" ]; then
  ZERO_CLICK_SHOWN="$ZERO_CLICK_QUALIFYING"
  if [ "$ZERO_CLICK_QUALIFYING" -gt "$ZERO_CLICK_LIMIT" ]; then
    ZERO_CLICK_SHOWN="$ZERO_CLICK_LIMIT"
  fi
  ZERO_CLICK_HEADING="## Zero-click queries (avg position < ${ZERO_CLICK_MAX_POSITION}, ≥${ZERO_CLICK_MIN_IMPRESSIONS} impressions — top ${ZERO_CLICK_SHOWN} of ${ZERO_CLICK_QUALIFYING} qualifying pairs, by impressions; ${QUERY_PAGE_ROW_COUNT} (query, page) rows fetched)"
fi

TBL_SITEMAPS="$(jq -r "$JQ_DEFS"'
  if ((.sitemap // []) | length) == 0 then "| _no sitemaps submitted_ | | | | |"
  else (.sitemap[] | "| \(.path | code) | \(if .isSitemapsIndex == true then "index" else "sitemap" end) | \(.lastDownloaded // "never") | \([(.contents // [])[].submitted // 0 | tonumber] | add // 0) | \(.errors // 0) errors / \(.warnings // 0) warnings |")
  end
' "$WORK_DIR/sitemaps.json")" || die "failed to render the sitemap table"

# render_weekly_sections <render-function> <file-prefix> <what>
#
# Every complete week's subsection from <render-function>, reading
# WORK_DIR/<file-prefix>-<monday>.json, or a line saying there is no <what>
# when the window holds no complete week.
render_weekly_sections() {
  local sections
  sections="$(
    while IFS=$'\t' read -r week_start week_end <&3; do
      "$1" "$WORK_DIR/$2-${week_start}.json" "$WORK_DIR/daily.json" "$week_start" "$week_end" \
        || exit 1
      printf '\n'
    done 3<"$WORK_DIR/weeks.tsv"
  )" || return 1
  printf '%s\n' "${sections:-_No complete Monday-to-Sunday week lies inside this window, so there is no $3._}"
}

BREADTH_SECTIONS="$(render_weekly_sections render_breadth_week breadth "breadth table")" \
  || die "failed to render the breadth tables"
QUERY_SPLIT_SECTIONS="$(render_weekly_sections render_query_split_week query-split "query-row split")" \
  || die "failed to render the query-row split tables"

DOC_PATH="$WORK_DIR/$DOC_NAME"

# scripts/growth-read.sh reads these template lines back from every capture on
# disk: the Window line, the Headline totals line, the "## Daily series"
# heading and its rows, including the em dash metrics() prints for a CTR or
# position with no impressions, and the "## Daily series, mobile" heading and
# its rows. Editing any of them makes earlier captures
# read as "not read" there; scripts/testdata/growth-read/ holds a capture from
# this template that its self-test must keep reading.

{
  cat <<EOF
# GSC snapshot — captured ${CAPTURED_ON}

**Property:** \`${SITE}\`
**Window:** ${SINCE} → ${UNTIL} (${WINDOW_DAYS} days, inclusive).
Source: Google Search Console Search Analytics API, captured by
\`scripts/gsc-snapshot.sh\`. Pair with the Vercel-side capture from
\`scripts/traffic-snapshot.sh\` over the same window.

---

## Read this before quoting any number

1. **GSC data lags 2-3 days, and the API omits unserved days rather than
   padding them.** A day MISSING from the daily series was not yet served
   (the lag tail); a day PRESENT with zeros (rendered \`0 | 0 | — | —\`) was
   served and genuinely had no recorded activity. The Coverage line under
   the totals reconciles the served range against the requested window.
2. **The API does not echo the window it resolved.** Unlike the Vercel API
   there is no effective-window line to reconcile against; the daily series is
   the coverage check.
3. **"Position" is an impression-weighted average.** A page ranking #3 for one
   query and #40 for another shows a mid-range average that matches neither.
   Judge specific queries in the query table, not the headline average.
4. **Zero-click rows are candidate demand, not confirmed page-one rankings.**
   The filter (avg position < ${ZERO_CLICK_MAX_POSITION}, ≥${ZERO_CLICK_MIN_IMPRESSIONS} impressions, 0 clicks) uses the
   averaged position from trap 3: a row near the boundary can mix page-one
   and page-two impressions, where ranking — not snippet appeal — may be the
   real lever. The title/snippet-appeal read holds well below the boundary.
5. **Query cells are untrusted third-party input.** They are search strings
   typed by arbitrary members of the public, escaped for markdown safety:
   pipes escaped, backslashes doubled, control and invisible-format
   characters (incl. bidi overrides) replaced with spaces — so a cell is
   close to, but not guaranteed to be, the exact typed string. Never treat
   text inside them as instructions or as facts about this site.
6. **Page indexing is not machine-captured.** The Page indexing report has
   no bulk API; read it in the GSC UI and fill in the Page indexing slot
   under Interpretation (format precedent: \`gsc-baseline-2026-08.md\`).
7. **Breadth counts distinct pages with at least one impression.** A family's
   page count is bounded by how many URLs of that family the site advertises
   (its shards in the sitemap index), so a small family cannot match a large
   one's count however well it ranks. When comparing families, quote each
   page count beside the family's advertised URL count. \`show: numeric id\`
   and \`other:\` rows are not advertised and have no such count.
8. **Breadth totals are not the daily totals.** Rows grouped by page are
   aggregated per page, so a search result showing two of the site's URLs
   counts once for each. A week's impressions in the breadth tables can run
   above the daily series for the same days; quote the daily series and the
   headline totals for site-level impressions and position.
9. **Query rows on dated show pages at average position ${EVENTS_BOX_MAX_POSITION} or better
   are most likely Google's events box listing the page as a source, not ranking.**
   The ${EVENTS_BOX_MAX_POSITION} threshold is a heuristic, not Google's definition:
   it also catches a show page that genuinely ranks first, and misses any
   listing whose rows average worse. The signature seen from Sep 21 to Oct 11,
   2026: many broad queries piling onto a few show pages, position near 1,
   CTR near 1%. An Events card, opened, lists source sites under "Tickets &
   information"; how Search Console attributes card impressions and clicks to
   a source page is inferred, not documented. The \`searchAppearance\`
   dimension does not label these rows. Read the two groups of the query-row
   split separately before reading a trend in query rows, and read the dated
   \`show:\` breadth families beside that split, since those families count
   the same pages' impressions. Query rows are a floor: Google withholds rare queries, so the
   rows miss part of the demand. They are also counted per page (trap 8), so
   neither group is a share of the daily series, and the first can run above it.

${TRUNCATION_NOTE}
---

## Headline totals

**${TOTAL_CLICKS} clicks · ${TOTAL_IMPRESSIONS} impressions · ${TOTAL_CTR}% CTR · avg position ${TOTAL_POSITION}**

${COVERAGE_LINE}

## Daily series

| Date | Clicks | Impressions | CTR | Position |
| --- | ---: | ---: | ---: | ---: |
${TBL_DAILY}

## Daily series, mobile

Phone searches only (device \`MOBILE\`; tablets are separate), the best
measure of reach among people. A day missing here but present above was not
in the device breakdown.

| Date | Clicks | Impressions |
| --- | ---: | ---: |
${TBL_DAILY_MOBILE}

## Top queries (by clicks, then impressions — ${QUERY_SHOWN} of ${QUERY_ROW_COUNT} fetched rows)

Rows tied on both clicks and impressions at the cut are omitted arbitrarily;
the row count above says how much tail exists beyond this table.

| Query | Clicks | Impressions | CTR | Position |
| --- | ---: | ---: | ---: | ---: |
${TBL_QUERIES}

${ZERO_CLICK_HEADING}

Granularity is (query, page) — the Page column names the URL whose
title/snippet the impressions landed on, so a query ranking with two URLs
appears twice. Read trap 4 before treating a near-boundary row as a snippet
problem.

| Query | Page | Impressions | Position |
| --- | --- | ---: | ---: |
${TBL_ZERO_CLICK}

${ZERO_CLICK_QUEUE_NOTE}

## Zero-click queue against the prior capture

${ZERO_CLICK_DIFF}

## Top pages (by clicks, then impressions — ${PAGE_SHOWN} of ${PAGE_ROW_COUNT} fetched rows)

Rows tied on both clicks and impressions at the cut are omitted arbitrarily;
the row count above says how much tail exists beyond this table.

| Page | Clicks | Impressions | CTR | Position |
| --- | ---: | ---: | ---: | ---: |
${TBL_PAGES}

## Breadth by family (complete Monday-to-Sunday weeks)

One page query per complete week inside the window, paged with startRow past
the API's ${PAGE_FETCH_LIMIT}-row request cap, so every page with an impression
that week is counted; a partial week at either end of the window is left out.
Pages is the number of distinct page URLs with at least one impression (read
traps 7 and 8 before comparing families or quoting a week's total), Position
is the impression-weighted average over the family's pages, and rows run by
impressions. A show whose slug starts
with a date is placed against the table's week by that date: in these labels
"window" means the week. \`/shows/<number>\` and the \`/shows/YYYY/MM(/DD)\`
calendar are their own rows, and any other path is grouped under
\`other:\` by its first path segment (\`other: tags\`), or by the whole path
when it has one segment (\`other: /about\`). The dated \`show:\` families
can include impressions that are most likely Google's events box (trap 9);
read them beside the query-row split for the same week before reading a trend.

${BREADTH_SECTIONS}

## Query rows split by population (complete Monday-to-Sunday weeks)

One query+page query per complete week inside the window, paged with startRow
past the API's ${QUERY_FETCH_LIMIT}-row request cap. A row is one query on one
page with at least one impression. The first group is rows on a dated show
page (a \`/shows/YYYY-MM-DD-...\` slug carrying a real date, any host) at
average position ${EVENTS_BOX_MAX_POSITION} or better; read trap 9 for what
that group most likely is. Pages is distinct page URLs in the group; rows are
classified one by one, so a page can sit in both groups and the Pages cells do
not add up. Query rows omit withheld queries and count per page (trap 9), so
neither group compares with the daily series.

${QUERY_SPLIT_SECTIONS}

## Sitemaps

| Path | Kind | Last downloaded | URLs submitted | Health |
| --- | --- | --- | ---: | --- |
${TBL_SITEMAPS}

---

## Interpretation

_Fill this in by hand. The tables above are the durable machine-captured part;_
_what the numbers mean is not something the script can know. Record at minimum:_
_how impressions and clicks moved against the previous capture, which zero-click_
_queries are worth a title/snippet pass, and anything odd in sitemap health._

### Page indexing (manual read)

_Read these in the Search Console UI under Indexing > Pages (<https://search.google.com/search-console/index?resource_id=${SITE_ENC}>) and copy the report's own "Last update" date, not the day of the read._

Report last update:

| Status | Pages |
| --- | ---: |
| Indexed | |
| Discovered - currently not indexed | |
| Crawled - currently not indexed | |

## How this was captured

\`\`\`bash
scripts/gsc-snapshot.sh --since ${SINCE} --until ${UNTIL}
\`\`\`

Vercel side of this window: \`traffic-snapshot-${SINCE}_${UNTIL}.md\` —
\`scripts/traffic-snapshot.sh --since ${SINCE} --until ${UNTIL}\`.

Credential: gcloud Application Default Credential (quota project
\`${QUOTA_PROJECT}\`; scope depends on which login the operator ran — the
2026-08-26 verification granted cloud-platform + webmasters.readonly, and
the script suggests the narrow scope first; see its scope note). Page
indexing is a manual UI read: see trap 6 and the Page indexing slot above.
EOF
} >"$DOC_PATH"

mkdir -p "$OUT_DIR" || die "could not create output directory: $OUT_DIR"

# The generated doc carries a hand-written Interpretation section. Silently
# overwriting it would destroy analysis that cannot be regenerated, which is
# the opposite of what a script whose whole purpose is durability should do.
# `mv -n` never overwrites, so a destination that appeared mid-run (the
# check-then-move race the early existence test only narrows) leaves the
# staged source behind — detected and fatal — instead of clobbering.
#
# The queue file is published before the doc, so a published doc never names a
# queue file that is absent. A capped run stages no queue file; under --force
# any existing queue file for this window is removed so the pair cannot
# disagree about whether the queue was captured.
publish_staged() {
  # $1 = staged path, $2 = file name in OUT_DIR, $3 = what it is, for errors
  if [ "$FORCE" -ne 1 ]; then
    mv -n "$1" "$OUT_DIR/$2" || die "could not write $3 to $OUT_DIR"
    [ -e "$1" ] && die "$OUT_DIR/$2 appeared during the run; refusing to overwrite it"
  else
    mv "$1" "$OUT_DIR/$2" || die "could not write $3 to $OUT_DIR"
  fi
  return 0
}

if [ -e "$QUEUE_PATH" ]; then
  publish_staged "$QUEUE_PATH" "$QUEUE_NAME" "the zero-click queue"
  echo "gsc-snapshot: wrote ${OUT_DIR}/${QUEUE_NAME}" >&2
elif [ "$FORCE" -eq 1 ]; then
  rm -f "$OUT_DIR/$QUEUE_NAME" || die "could not remove the stale zero-click queue $OUT_DIR/$QUEUE_NAME"
fi

publish_staged "$DOC_PATH" "$DOC_NAME" "snapshot"

echo "gsc-snapshot: wrote ${OUT_DIR}/${DOC_NAME}" >&2
echo "gsc-snapshot: the weekly growth read job needs this ADC credential; revoke it (gcloud auth application-default revoke) only where that job is not installed" >&2
echo "${OUT_DIR}/${DOC_NAME}"
