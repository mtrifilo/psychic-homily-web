#!/usr/bin/env bash
#
# Run the monthly growth read as one command over one fixed window.
#
# WHY THIS EXISTS
# ---------------
# The read used to depend on whoever ran it: which window, how the two
# snapshot docs were joined into weeks, whether the google.com visitor figure
# was checked against Search Console clicks, and which Google updates and
# production promotes were looked up. This script fixes all four:
#
#   1. The window. By default, the four most recent complete Monday-to-Sunday
#      weeks whose Sunday is at least three days before today (UTC), three
#      days being Search Console's serving lag. --since and --until override
#      it for a one-off, and the doc then says the window is not the standard
#      one.
#   2. The snapshots. It runs scripts/gsc-snapshot.sh and
#      scripts/traffic-snapshot.sh over that window with explicit dates, or
#      reuses a snapshot doc already in --out. It never passes --force: the
#      snapshot docs carry hand-written analysis.
#   3. The join. It reads the two docs' daily tables back and writes one row
#      per Monday week across this window and the previous one (the 28 days
#      ending the day before --since), with the google.com visitor figure
#      divided by Search Console clicks and a mark where that ratio is above
#      RATIO_MARK. It does not capture the previous window: when its docs are
#      missing the read says which, and how to add them.
#   4. The scorecard. The read opens with one row per complete Monday week:
#      sign-ups, active, engaged and returned accounts from an accounts totals
#      doc, beside Google clicks, mobile impressions and iOS visitor-days from
#      the snapshot docs. A figure that was not read, not recorded or is too
#      new says so in words, never as zero. A second table shows what visitors
#      did in those weeks, from the same accounts doc.
#   5. The context. The Google Search Status incidents that overlap the
#      window, and the prod-* release tags (scripts/record_production_release.sh)
#      dated inside it. A source that cannot be read is reported as unreadable,
#      never as an empty list, and does not fail the run.
#
# It never reads the production database. The accounts figures come from the
# newest accounts-snapshot-<date>-totals.md already in --out, dated today or
# earlier; without one the scorecard says they were not read. Only the
# scheduled job (scripts/growth-read-job.sh) captures that doc unasked.
#
# It reads the snapshot docs, not the APIs: the snapshot scripts own the API
# calls. A doc whose shape it does not recognise is refused with a reason, so
# a template change shows up as "not read", never as a wrong figure.
#
# Usage:
#   scripts/growth-read.sh [--out DIR] [--since DATE --until DATE]
#
#   --out DIR      Directory holding the snapshot docs and the read. Default:
#                  docs/research relative to the repo root (gitignored and
#                  absent from fresh worktrees, so pass it explicitly outside
#                  the main checkout).
#   --since DATE   Window start (YYYY-MM-DD). Must be given with --until.
#   --until DATE   Window end (YYYY-MM-DD), inclusive. Must be given with
#                  --since.
#
# Writes growth-read-<since>_<until>.md into --out and refuses to overwrite
# one: delete it to regenerate (the snapshot docs are reused). The last line
# on stdout is the path written.
#
# Exit status: 0 when the read was written; 3 when this window's read already
# exists (nothing written; the last line on stdout is its path), which a
# scheduled run treats as done, not failed; 4 when the read was written but a
# snapshot doc of this window, the accounts totals doc or its visitor actions
# table was refused (the read says which and why; the last line on stdout is its
# path; a refused doc of the previous window only warns); 1 on any other failure.
#
# Requires: bash, curl, git, python3; plus whatever the snapshot scripts need
# when a snapshot doc is not already in --out (the gcloud Application Default
# Credential, and VERCEL_API_KEY in the environment).

set -euo pipefail

# A week or window whose google.com visitor-days (left-out segments removed)
# per Search Console click is above this is marked. Search visits and clicks
# should track each other; well above one means the visitor series counts
# visits Search Console does not.
RATIO_MARK="1.5"

STATUS_FEED_URL="https://status.search.google.com/incidents.json"

# Exit statuses a caller can act on without reading messages; see the header.
EXIT_READ_EXISTS=3
EXIT_DOC_REFUSED=4

SINCE=""
UNTIL=""
OUT_DIR=""

die() {
  printf 'growth-read: %s\n' "$1" >&2
  exit 1
}

usage() {
  cat <<'USAGE'
Run the growth read: both snapshots over one window, joined into weekly rows.

Usage:
  scripts/growth-read.sh [--out DIR] [--since DATE --until DATE]

  --out DIR      Directory holding the snapshot docs and the read. Default:
                 docs/research relative to the repo root.
  --since DATE   Window start (YYYY-MM-DD), given together with --until.
  --until DATE   Window end (YYYY-MM-DD), inclusive.

Without --since and --until the window is the four most recent complete
Monday-to-Sunday weeks whose Sunday is at least three days before today (UTC).
Writes growth-read-<since>_<until>.md and refuses to overwrite it. The
accounts figures come from an accounts totals doc already in --out; this
script never reads the production database.
USAGE
}

# read_exists <message>: stop because this window's read is already there.
read_exists() {
  printf 'growth-read: %s\n' "$1" >&2
  printf '%s\n' "$OUT_DIR/$DOC_NAME"
  exit "$EXIT_READ_EXISTS"
}

usage_and_exit() {
  if [ "${1:-0}" -eq 0 ]; then usage; else usage >&2; fi
  exit "${1:-0}"
}

require_value() {
  case "${2:-}" in
    ''|--*) die "$1 requires a value" ;;
  esac
}

require_iso_date() {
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

while [ $# -gt 0 ]; do
  case "$1" in
    --out)   require_value --out "${2:-}";   OUT_DIR="$2"; shift 2 ;;
    --since) require_value --since "${2:-}"; SINCE="$2"; shift 2 ;;
    --until) require_value --until "${2:-}"; UNTIL="$2"; shift 2 ;;
    -h|--help) usage_and_exit 0 ;;
    *) printf 'growth-read: unknown argument %s\n\n' "$1" >&2; usage_and_exit 1 ;;
  esac
done

command -v curl    >/dev/null 2>&1 || die "curl is required"
command -v git     >/dev/null 2>&1 || die "git is required"
command -v python3 >/dev/null 2>&1 || die "python3 is required"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(git -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null)" \
  || die "$SCRIPT_DIR is not inside a git checkout"

TODAY="$(date -u +%Y-%m-%d)"
require_iso_date "$TODAY" "today"

# The standard window: its last day is the latest Sunday at least three days
# before today, and it runs back four whole weeks from there.
# Each python3 result is captured before `read` splits it: `read <<<"$(...)"`
# reports read's own status, so a failing python3 would pass unnoticed.
standard="$(python3 -c '
import datetime, sys
latest = datetime.date.fromisoformat(sys.argv[1]) - datetime.timedelta(days=3)
until = latest - datetime.timedelta(days=(latest.weekday() - 6) % 7)
print(until - datetime.timedelta(days=27), until, latest)
' "$TODAY")" || die "could not compute the standard window"
read -r STANDARD_SINCE STANDARD_UNTIL LATEST_UNTIL <<<"$standard"

if [ -z "$SINCE" ] && [ -z "$UNTIL" ]; then
  SINCE="$STANDARD_SINCE"
  UNTIL="$STANDARD_UNTIL"
elif [ -z "$SINCE" ] || [ -z "$UNTIL" ]; then
  die "--since and --until go together; pass both, or neither for the standard window"
fi
require_iso_date "$SINCE" "--since"
require_iso_date "$UNTIL" "--until"

# The previous window is the 28 days ending the day before this one, whatever
# this window's length: a one-off window is compared with a standard-length
# period, not with a window of its own odd length.
previous="$(python3 -c '
import datetime, sys
since = datetime.date.fromisoformat(sys.argv[1])
until = datetime.date.fromisoformat(sys.argv[2])
if since > until:
    sys.exit(1)
print(since - datetime.timedelta(days=28), since - datetime.timedelta(days=1))
' "$SINCE" "$UNTIL")" || die "--since ($SINCE) must not be after --until ($UNTIL)"
read -r PREV_SINCE PREV_UNTIL <<<"$previous"

# A snapshot captured over days Search Console has not served yet is short,
# and every later run would reuse it, so a window may not end inside the lag.
if [[ "$UNTIL" > "$LATEST_UNTIL" ]]; then
  die "--until ($UNTIL) is inside Search Console's three-day lag; the latest end on $TODAY is $LATEST_UNTIL"
fi

while [ "${OUT_DIR}" != "${OUT_DIR%/}" ] && [ -n "${OUT_DIR%/}" ]; do
  OUT_DIR="${OUT_DIR%/}"
done
[ -n "$OUT_DIR" ] || OUT_DIR="$REPO_ROOT/docs/research"

DOC_NAME="growth-read-${SINCE}_${UNTIL}.md"
GSC_DOC="gsc-snapshot-${SINCE}_${UNTIL}.md"
TRAFFIC_DOC="traffic-snapshot-${SINCE}_${UNTIL}.md"

if [ "$SINCE" = "$STANDARD_SINCE" ] && [ "$UNTIL" = "$STANDARD_UNTIL" ]; then
  echo "growth-read: window ${SINCE} → ${UNTIL} (the standard window on ${TODAY})" >&2
else
  echo "growth-read: window ${SINCE} → ${UNTIL} (NOT the standard window, which on ${TODAY} is ${STANDARD_SINCE} → ${STANDARD_UNTIL})" >&2
fi

# Early so a mistaken re-run costs no API calls; the publication step's
# `mv -n` is what closes the overwrite race.
[ -e "$OUT_DIR/$DOC_NAME" ] \
  && read_exists "$OUT_DIR/$DOC_NAME already exists; read it, or delete it to regenerate"

mkdir -p "$OUT_DIR" || die "could not create output directory: $OUT_DIR"

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/growth-read.XXXXXX")"
cleanup() { rm -rf "$WORK_DIR"; }
trap cleanup EXIT

# ensure_snapshot <script> <doc-name>: reuse the doc when it is already in
# OUT_DIR, otherwise run the snapshot script over the window. Never --force.
ensure_snapshot() {
  local written
  if [ -e "$OUT_DIR/$2" ]; then
    echo "growth-read: reusing $OUT_DIR/$2" >&2
    return 0
  fi
  echo "growth-read: running $1 ..." >&2
  written="$(bash "$SCRIPT_DIR/$1" --since "$SINCE" --until "$UNTIL" --out "$OUT_DIR" | tail -n 1)" \
    || die "$1 failed; its message is above"
  [ "$written" = "$OUT_DIR/$2" ] && [ -e "$written" ] \
    || die "$1 did not write $OUT_DIR/$2 (it reported: ${written:-nothing})"
}

ensure_snapshot gsc-snapshot.sh "$GSC_DOC"
ensure_snapshot traffic-snapshot.sh "$TRAFFIC_DOC"

# Context sources. Each one's outcome is recorded as ok or as the reason it
# could not be read; the renderer turns a reason into an "unreadable" line.
FEED_STATE="ok"
if ! feed_status="$(curl -sS --max-time 30 --proto '=https' --proto-redir '=https' \
    -o "$WORK_DIR/incidents.json" -w '%{http_code}' "$STATUS_FEED_URL" 2>"$WORK_DIR/feed-error")"; then
  FEED_STATE="the request failed ($(head -n 1 "$WORK_DIR/feed-error"))"
elif [ "$feed_status" != "200" ]; then
  FEED_STATE="the feed answered HTTP ${feed_status}"
fi

# The tags are read from origin, where the release recorder pushes them: a
# local checkout's tags can lag, and a missing promote would read as none.
TAGS_STATE="ok"
if ! GIT_TERMINAL_PROMPT=0 git -C "$REPO_ROOT" ls-remote --tags origin 'refs/tags/prod-*' \
    >"$WORK_DIR/tags" 2>"$WORK_DIR/tags-error"; then
  TAGS_STATE="git ls-remote origin failed ($(head -n 1 "$WORK_DIR/tags-error"))"
fi

REFUSED_MARK="$WORK_DIR/refused" python3 - "$OUT_DIR" "$SINCE" "$UNTIL" "$PREV_SINCE" "$PREV_UNTIL" \
  "$STANDARD_SINCE" "$STANDARD_UNTIL" "$TODAY" "$RATIO_MARK" \
  "$STATUS_FEED_URL" "$WORK_DIR/incidents.json" "$FEED_STATE" "$WORK_DIR/tags" "$TAGS_STATE" \
  >"$WORK_DIR/$DOC_NAME" <<'PY' || die "could not render the growth read"
import datetime, decimal, fractions, json, os, re, sys

(out_dir, since, until, prev_since, prev_until, std_since, std_until, today,
 ratio_mark, feed_url, feed_path, feed_state, tags_path, tags_state) = sys.argv[1:15]
MARK = fractions.Fraction(ratio_mark)
DATE = r"[0-9]{4}-[0-9]{2}-[0-9]{2}"
NUMBER = r"[0-9]+(?:\.[0-9]+)?"
# The gsc doc prints this for a CTR or position with no impressions behind it.
NO_VALUE = "\u2014"
D = datetime.date.fromisoformat


class Refused(Exception):
    pass


def refuse(reason):
    raise Refused(reason)


def read_lines(path):
    try:
        with open(path, encoding="utf-8") as handle:
            return handle.read().split("\n")
    except (OSError, UnicodeDecodeError) as exc:
        refuse(f"could not read it: {type(exc).__name__}")


def check_window(lines, start, end):
    window = [line for line in lines if line.startswith("**Window:** ")]
    if len(window) != 1 or not window[0].startswith(f"**Window:** {start} → {end} ("):
        refuse("its Window line does not match its filename")


def heading_index(lines, heading):
    if lines.count(heading) != 1:
        refuse(f"it does not have exactly one {heading} heading")
    return lines.index(heading)


def single(lines, pattern, what, full=True):
    found = [m for m in ((re.fullmatch if full else re.match)(pattern, line) for line in lines) if m]
    if len(found) != 1:
        refuse(f"it has no single {what}")
    return found[0]


def table_rows(lines, row_pattern, allowed, start, end, what):
    """Rows of one markdown table, keyed by date; any other table line refuses."""
    rows = {}
    for line in lines:
        if not line.startswith("|"):
            continue
        match = re.fullmatch(row_pattern, line)
        if match:
            day = match.group(1)
            if not start <= day <= end or day in rows:
                refuse(f"its {what} has a row outside the window or a repeated date")
            rows[day] = match.groups()[1:]
        elif line not in allowed:
            refuse(f"its {what} has an unrecognised row")
    return rows


def read_mobile(lines, daily, start, end):
    """The mobile daily series, or None for a capture made before it existed."""
    if not any(line.startswith(MOBILE_HEADING) for line in lines):
        return None
    first = heading_index(lines, MOBILE_HEADING) + 1
    last = next((i for i in range(first, len(lines)) if lines[i].startswith("## ")), len(lines))
    raw = table_rows(lines[first:last], rf"\| ({DATE}) \| ([0-9]+) \| ([0-9]+) \|",
                     ("| Date | Clicks | Impressions |", "| --- | ---: | ---: |", "| _no data in this window_ | | |"),
                     start, end, "mobile daily series")
    if not set(raw) <= set(daily):
        refuse("its mobile daily series has a day its daily series lacks")
    return {day: int(impressions) for day, (_, impressions) in raw.items()}


def read_gsc(path, start, end):
    lines = read_lines(path)
    check_window(lines, start, end)
    head = single(lines, rf"\*\*([0-9]+) clicks · ([0-9]+) impressions · ({NO_VALUE}|{NUMBER})% CTR · avg position ({NO_VALUE}|{NUMBER})\*\*",
                  "headline totals line")
    first = heading_index(lines, "## Daily series") + 1
    last = next((i for i in range(first, len(lines)) if lines[i].startswith("## ")), len(lines))
    raw = table_rows(lines[first:last],
                     rf"\| ({DATE}) \| ([0-9]+) \| ([0-9]+) \| (?:{NO_VALUE}|{NUMBER}%) \| ({NO_VALUE}|{NUMBER}) \|",
                     ("| Date | Clicks | Impressions | CTR | Position |",
                      "| --- | ---: | ---: | ---: | ---: |",
                      "| _no data in this window_ | | | | |"),
                     start, end, "daily series")
    daily = {}
    for day, (clicks, impressions, position) in raw.items():
        if (position == NO_VALUE) != (impressions == "0"):
            refuse("its daily series has a position cell that does not fit its impressions")
        daily[day] = (int(clicks), int(impressions),
                      decimal.Decimal(0) if position == NO_VALUE else decimal.Decimal(position))
    return {"clicks": int(head.group(1)), "impressions": int(head.group(2)),
            "ctr": head.group(3), "position": head.group(4), "daily": daily,
            "mobile": read_mobile(lines, daily, start, end)}


TRAFFIC_ROW = rf"\| ({DATE}) \| ([0-9]+) \| ([0-9]+) \|"
TRAFFIC_ALLOWED = ("| Date | Visitors | Pageviews |", "| --- | ---: | ---: |", "| _no data in this window_ | | |")
MOBILE_HEADING = "## Daily series, mobile"
IOS_HEADING = "## iOS daily series"
OS_HEADING = "### By operating system"
KEPT_HEADING = "### Daily, left-out segments removed"


def visitor_rows(lines, start, end, what):
    rows = table_rows(lines, TRAFFIC_ROW, TRAFFIC_ALLOWED, start, end, what)
    return {day: (int(v), int(p)) for day, (v, p) in rows.items()}


def read_ios(lines, start, end):
    """The iOS daily series, or None for a capture made before it existed."""
    if not any(line.startswith(IOS_HEADING) for line in lines):
        return None
    first = heading_index(lines, IOS_HEADING) + 1
    last = next((i for i in range(first, len(lines)) if lines[i].startswith("## ")), len(lines))
    head = single(lines[first:last], r"\*\*([0-9]+) iOS visitor-days\*\*", "iOS headline count", full=False)
    rows = visitor_rows(lines[first:last], start, end, "iOS daily table")
    if sum(v for v, _ in rows.values()) != int(head.group(1)):
        refuse("its iOS daily table does not sum to its headline count")
    return {day: v for day, (v, _) in rows.items()}


def read_traffic(path, start, end):
    lines = read_lines(path)
    check_window(lines, start, end)
    section = heading_index(lines, "## Google organic")
    daily = heading_index(lines, "### Daily")
    landing = heading_index(lines, "### Landing pages")
    if not section < daily < landing:
        refuse("its Google organic headings are out of order")
    head = single(lines[section:daily], r"\*\*([0-9]+) google\.com-referred visitors\*\*", "google.com headline count", full=False)
    google_filter = single(lines[section:daily], r"Filter: `(.+)`", "google.com Filter line").group(1)
    rows = visitor_rows(lines[daily + 1:landing], start, end, "google.com daily table")
    if sum(v for v, _ in rows.values()) != int(head.group(1)):
        refuse("its google.com daily table does not sum to its headline count")
    result = {"filter": google_filter, "visitors": int(head.group(1)), "daily": rows, "kept": None,
              "ios": read_ios(lines, start, end)}

    marks = (lines.count(OS_HEADING), lines.count(KEPT_HEADING))
    if marks == (0, 0):
        # Captured before the split, unless a renamed heading left its other
        # lines behind: that is a shape this reader does not know.
        if any(line.startswith("Filter, left-out segments removed:") or "visitors, left-out segments removed**" in line
               for line in lines):
            refuse("it carries left-out-segments lines without their headings")
        return result
    if marks != (1, 1):
        refuse("its left-out-segments subsections are not one each")
    by_os, kept = lines.index(OS_HEADING), lines.index(KEPT_HEADING)
    if not landing < by_os < kept:
        refuse("its left-out-segments subsections are out of order")
    stop = next((i for i in range(kept + 1, len(lines)) if lines[i].startswith("#")), len(lines))
    body = lines[kept + 1:stop]
    kept_head = single(body, r"\*\*([0-9]+) google\.com-referred visitors, left-out segments removed\*\* \(([0-9]+) pageviews\)",
                       "left-out-segments headline", full=False)
    kept_filter = single(body, r"Filter, left-out segments removed: `(.+)`", "left-out-segments Filter line").group(1)
    left_out = single(body, r"Left out: (.+)", "Left out line").group(1)
    if not kept_filter.startswith(google_filter + " and "):
        refuse("its left-out-segments filter does not extend its google.com filter")
    kept_rows = visitor_rows(body, start, end, "left-out-segments daily table")
    if (sum(v for v, _ in kept_rows.values()), sum(p for _, p in kept_rows.values())) != (int(kept_head.group(1)), int(kept_head.group(2))):
        refuse("its left-out-segments daily table does not sum to its headline")
    result["kept"] = {"filter": kept_filter, "left_out": left_out, "visitors": int(kept_head.group(1)),
                      "pageviews": int(kept_head.group(2)), "daily": kept_rows}
    return result


# The accounts totals doc's weekly table; scripts/accounts-snapshot.sh's header
# states its format. A doc of another database would put invented or foreign
# accounts in the scorecard, so the target is checked, project included.
ACCOUNTS_MARKER = "<!-- accounts-weekly v1 -->"
ACCOUNTS_TARGET = "- Target: production (Railway project `psychic-homily`, environment `production`, "
ACCOUNTS_COUNTS = ("sign_ups", "active_28d", "engaged_28d_at_least", "engaged_28d_unknown",
                   "measured_7d", "returned_7d", "measured_30d", "returned_30d")
ACCOUNTS_WORDS = {"not_recorded": "not recorded", "too_new": "too new"}


def read_accounts(path, start, end):
    lines = read_lines(path)
    if lines[0] != f"# Accounts snapshot {start}":
        refuse("its first line does not match its filename")
    if len([line for line in lines if line.startswith(ACCOUNTS_TARGET)]) != 1:
        refuse("its Target line does not name this site's production database")
    if lines.count(ACCOUNTS_MARKER) != 1:
        refuse(f"it does not have exactly one {ACCOUNTS_MARKER} line")
    table = []
    for line in lines[lines.index(ACCOUNTS_MARKER) + 2:]:
        if not line.startswith("|"):
            break
        table.append([cell.strip() for cell in line.strip("|").split("|")])
    if len(table) < 3:
        refuse("its weekly table has no rows")
    header = table[0]
    wanted = ("week_start", "window_days") + ACCOUNTS_COUNTS
    if any(header.count(name) != 1 for name in wanted):
        refuse("its weekly table lacks a column this reader needs")
    weeks = {}
    for cells in table[2:]:
        if len(cells) != len(header):
            refuse("its weekly table has a row of another length")
        row = dict(zip(header, cells))
        week = row["week_start"]
        if not re.fullmatch(DATE, week) or week in weeks:
            refuse("its weekly table has a bad or repeated week_start")
        if row["window_days"] not in ("full", "partial", "none") \
                or not all(re.fullmatch(r"[0-9]+", row[name]) or row[name] in ACCOUNTS_WORDS for name in ACCOUNTS_COUNTS):
            refuse("its weekly table has a cell this reader does not know")
        for one, other in (("active_28d", "engaged_28d_at_least"), ("active_28d", "engaged_28d_unknown"),
                           ("measured_7d", "returned_7d"), ("measured_30d", "returned_30d")):
            if row[one] != row[other] and (row[one] in ACCOUNTS_WORDS or row[other] in ACCOUNTS_WORDS):
                refuse("its weekly table has a figure without the one it belongs to")
        weeks[week] = row
    return {"date": start, "weeks": weeks, "actions": load_actions(lines, os.path.basename(path))}


# The same doc's visitor actions table, found by a marker of its own. Each
# column has a second one, <column>_signed_in, for the part of it that came from
# signed-in visitors.
ACTIONS_MARKER = "<!-- visitor-actions-weekly v1 -->"
ACTIONS_ANY_VERSION = "<!-- visitor-actions-weekly "
ACTIONS_COLUMNS = {"ticket_links_clicked": "Ticket links clicked", "list_players_opened": "Music players opened in show lists",
                   "pages_shared": "Pages shared", "calendar_adds": "Calendar adds",
                   "listen_links_clicked": "Bandcamp or Spotify links clicked"}


def read_actions(lines):
    if lines.count(ACTIONS_MARKER) != 1:
        refuse(f"it does not have exactly one {ACTIONS_MARKER} line")
    table = []
    for line in lines[lines.index(ACTIONS_MARKER) + 2:]:
        if not line.startswith("|"):
            break
        table.append([cell.strip() for cell in line.strip("|").split("|")])
    if len(table) < 3:
        refuse("its visitor actions table has no rows")
    header = table[0]
    figures_wanted = [name + part for name in ACTIONS_COLUMNS for part in ("", "_signed_in")]
    if any(header.count(name) != 1 for name in ["week_start", "week_days"] + figures_wanted):
        refuse("its visitor actions table lacks a column this reader needs")
    weeks = {}
    for cells in table[2:]:
        if len(cells) != len(header):
            refuse("its visitor actions table has a row of another length")
        row = dict(zip(header, cells))
        week = row["week_start"]
        if not re.fullmatch(DATE, week) or week in weeks:
            refuse("its visitor actions table has a bad or repeated week_start")
        if row["week_days"] not in ("full", "partial", "none"):
            refuse("its visitor actions table has a cell this reader does not know")
        shape = "not_recorded" if row["week_days"] == "none" else r"[0-9]+"
        if not all(re.fullmatch(shape, row[name]) for name in figures_wanted):
            refuse("its visitor actions table has a figure that does not fit its week_days")
        if row["week_days"] != "none" and any(int(row[name + "_signed_in"]) > int(row[name]) for name in ACTIONS_COLUMNS):
            refuse("its visitor actions table has a signed-in part larger than its total")
        weeks[week] = row
    return weeks


def load_actions(lines, name):
    """Refused on its own: a bad actions table never costs the accounts figures beside it."""
    if not any(line.startswith(ACTIONS_ANY_VERSION) for line in lines):
        return {"state": "missing"}
    try:
        return {"state": "ok", "weeks": read_actions(lines)}
    except Refused as exc:
        print(f"growth-read: WARNING: the visitor actions in {name} were not read: {exc}", file=sys.stderr)
        open(os.environ["REFUSED_MARK"], "a").close()
        return {"state": "refused", "reason": str(exc)}


def load_accounts():
    """The newest totals doc dated today or earlier; never an older one in place of a refused one."""
    names = [m for m in (re.fullmatch(rf"accounts-snapshot-({DATE})-totals\.md", name) for name in os.listdir(out_dir)) if m]
    dated = sorted(m.group(1) for m in names if m.group(1) <= today)
    if not dated:
        return {"state": "missing"}
    return load(read_accounts, f"accounts-snapshot-{dated[-1]}-totals.md", dated[-1], dated[-1], required=True)


def load(reader, name, start, end, required=False):
    path = os.path.join(out_dir, name)
    if not os.path.exists(path):
        return {"state": "missing", "name": name}
    try:
        return {"state": "ok", "name": name, "data": reader(path, start, end)}
    except Refused as exc:
        print(f"growth-read: WARNING: {name} was not read: {exc}", file=sys.stderr)
        # Only this window's docs: a refused doc of the previous window
        # costs the comparison, not this window's figures.
        if required or (start, end) == (since, until):
            open(os.environ["REFUSED_MARK"], "a").close()
        return {"state": "refused", "name": name, "reason": str(exc)}


def window(start, end):
    return {"since": start, "until": end,
            "gsc": load(read_gsc, f"gsc-snapshot-{start}_{end}.md", start, end),
            "traffic": load(read_traffic, f"traffic-snapshot-{start}_{end}.md", start, end)}


def days_between(start, end):
    day, last = D(start), D(end)
    while day <= last:
        yield day.isoformat()
        day += datetime.timedelta(days=1)


def half_up(value, places):
    quantum = decimal.Decimal(1).scaleb(-places)
    return str(decimal.Decimal(value).quantize(quantum, rounding=decimal.ROUND_HALF_UP))


def ratio_text(numerator, denominator, places):
    if denominator == 0:
        return "n/a"
    return half_up(decimal.Decimal(numerator) / decimal.Decimal(denominator), places)


def code(text):
    return "`" + text.replace("`", "'") + "`"


GSC_CELLS = ("clicks", "impressions", "ctr", "position")
SPLIT_CELLS = ("kept", "segments", "per_day", "per_visit", "ratio")
NO_SPLIT = "no split in this capture"


def not_read_cell(source):
    return "not read" if source["state"] == "refused" else "no doc"


def figures(windows, days):
    """The weekly-table cells for a set of days, each covered by one window."""
    covering = [w for w in windows if any(w["since"] <= d <= w["until"] for d in days)]
    cells = {}
    gsc_bad = next((w["gsc"] for w in covering if w["gsc"]["state"] != "ok"), None)
    traffic_bad = next((w["traffic"] for w in covering if w["traffic"]["state"] != "ok"), None)
    gsc, all_, kept = {}, {}, {}
    split = traffic_bad is None and all(w["traffic"]["data"]["kept"] for w in covering)
    for w in covering:
        span = [d for d in days if w["since"] <= d <= w["until"]]
        if gsc_bad is None:
            gsc.update({d: w["gsc"]["data"]["daily"][d] for d in span if d in w["gsc"]["data"]["daily"]})
        if traffic_bad is None:
            all_.update({d: w["traffic"]["data"]["daily"][d] for d in span if d in w["traffic"]["data"]["daily"]})
            if split:
                kept_daily = w["traffic"]["data"]["kept"]["daily"]
                kept.update({d: kept_daily[d] for d in span if d in kept_daily})

    def served(series, text):
        return text if len(series) == len(days) else f"{text} ({len(series)} of {len(days)} days)"

    if gsc_bad:
        cells.update(dict.fromkeys(GSC_CELLS, not_read_cell(gsc_bad)))
    else:
        clicks = sum(g[0] for g in gsc.values())
        impressions = sum(g[1] for g in gsc.values())
        weighted = sum(g[2] * g[1] for g in gsc.values())
        cells["clicks"] = served(gsc, str(clicks))
        cells["impressions"] = str(impressions)
        cells["ctr"] = "n/a" if impressions == 0 else ratio_text(clicks * 100, impressions, 2) + "%"
        cells["position"] = "n/a" if impressions == 0 else half_up(weighted / impressions, 1)

    cells["above"] = False
    if traffic_bad:
        cells.update(dict.fromkeys(("all",) + SPLIT_CELLS, not_read_cell(traffic_bad)))
        return cells
    cells["all"] = served(all_, str(sum(v for v, _ in all_.values())))
    if not split:
        cells.update(dict.fromkeys(SPLIT_CELLS, NO_SPLIT))
        return cells
    kept_visitors = sum(v for v, _ in kept.values())
    cells["kept"] = served(kept, str(kept_visitors))
    both = [d for d in kept if d in all_]
    cells["segments"] = served(both, str(sum(all_[d][0] - kept[d][0] for d in both)))
    cells["per_day"] = ratio_text(kept_visitors, len(kept), 1)
    cells["per_visit"] = ratio_text(sum(p for _, p in kept.values()), kept_visitors, 2)
    if gsc_bad:
        cells["ratio"] = not_read_cell(gsc_bad)
        return cells
    shared = [d for d in kept if d in gsc]
    numerator = sum(kept[d][0] for d in shared)
    denominator = sum(gsc[d][0] for d in shared)
    if denominator == 0:
        cells["ratio"] = "no clicks" if numerator else "n/a"
        above = numerator > 0
    else:
        above = fractions.Fraction(numerator, denominator) > MARK
        # Enough places that a marked figure never prints as the mark itself.
        places = 2
        while above and decimal.Decimal(ratio_text(numerator, denominator, places)) <= MARK and places < 6:
            places += 1
        cells["ratio"] = ratio_text(numerator, denominator, places)
    if len(shared) < len(days):
        cells["ratio"] += f" (over {len(shared)} days)"
    cells["above"] = above
    return cells


current = window(since, until)
previous = window(prev_since, prev_until)
accounts = load_accounts()
prev_states = (previous["gsc"]["state"], previous["traffic"]["state"])
# The headline compares whole windows, so it needs both previous docs; the
# weekly table shows whatever the previous window has, with "no doc" cells.
compared = [previous, current] if "missing" not in prev_states else [current]
weekly = [previous, current] if prev_states != ("missing", "missing") else [current]

out = []
emit = out.append
length = (D(until) - D(since)).days + 1
emit(f"# Growth read: {since} to {until}")
emit("")
emit(f"Generated {today} by `scripts/growth-read.sh` from the snapshot docs beside this file. "
     "Delete this file and re-run the script to regenerate it; the snapshot docs are reused, never overwritten.")
emit("")
emit(f"**Window:** {since} → {until} ({length} days, inclusive).")
if (since, until) == (std_since, std_until):
    emit(f"This is the standard window on {today}: the four most recent complete Monday-to-Sunday weeks "
         "whose Sunday is at least three days before the read.")
else:
    emit(f"**This is not the standard window.** It was passed with --since and --until; the standard window on "
         f"{today} is {std_since} → {std_until}. Compare it with other reads only with that in mind.")
emit(f"**Previous window:** {prev_since} → {prev_until} (the 28 days ending the day before this window).")
emit("")

# --- Weekly scorecard --------------------------------------------------------

NOT_READ = "not read"


def series_total(kind, name, days):
    """One snapshot series summed over a week, or the words for why there is none."""
    served = {}
    for w in (previous, current):
        span = [d for d in days if w["since"] <= d <= w["until"]]
        if not span:
            continue
        if w[kind]["state"] != "ok":
            return NOT_READ
        series = w[kind]["data"][name]
        if series is None:
            return "not captured"
        served.update({d: series[d] for d in span if d in series})
    if not served:
        return "no days served"
    total = sum(v[0] if isinstance(v, tuple) else v for v in served.values())
    return str(total) if len(served) == len(days) else f"{total} ({len(served)} of {len(days)} days)"


def account_cells(week):
    row = accounts["data"]["weeks"].get(week) if accounts["state"] == "ok" else None
    if row is None:
        return [NOT_READ] * 5

    def activity(text, plus=""):
        if text in ACCOUNTS_WORDS:
            return ACCOUNTS_WORDS[text]
        return text + plus + (" (partly recorded)" if row["window_days"] == "partial" else "")

    def returned(days):
        measured = row[f"measured_{days}d"]
        return ACCOUNTS_WORDS.get(measured) or f"{row[f'returned_{days}d']} of {measured}"

    unknown = row["engaged_28d_unknown"]
    plus = "+" if unknown not in ACCOUNTS_WORDS and int(unknown) > 0 else ""
    return [ACCOUNTS_WORDS.get(row["sign_ups"], row["sign_ups"]), activity(row["active_28d"]),
            activity(row["engaged_28d_at_least"], plus), returned(7), returned(30)]


def action_cells(week):
    actions = accounts["data"]["actions"] if accounts["state"] == "ok" else {"state": "missing"}
    row = actions["weeks"].get(week) if actions["state"] == "ok" else None
    if row is None:
        return [NOT_READ] * len(ACTIONS_COLUMNS)
    if row["week_days"] == "none":
        return [ACCOUNTS_WORDS["not_recorded"]] * len(ACTIONS_COLUMNS)
    note = ", partly recorded" if row["week_days"] == "partial" else ""
    return [f"{row[name]} ({row[name + '_signed_in']} signed in{note})" for name in ACTIONS_COLUMNS]


emit("## Weekly scorecard")
emit("")
# The previous window's weeks are worth rows when anything was read for them.
score_from = prev_since if prev_states != ("missing", "missing") or accounts["state"] == "ok" else since
score_weeks = []
monday = D(score_from) + datetime.timedelta(days=-D(score_from).weekday() % 7)
while monday + datetime.timedelta(days=6) <= D(until):
    score_weeks.append(monday)
    monday += datetime.timedelta(days=7)
if accounts["state"] == "ok":
    line = f"Accounts figures: `{accounts['name']}`, a read-only, totals-only read of production dated {accounts['data']['date']}."
    if accounts["data"]["date"] != today:
        line += (f" **That is not today ({today}):** a week it does not cover says \"not read\", "
                 "and \"too new\" and the accounts counted as measurable are as of its date. "
                 "On a scheduled read, today's accounts read failed; see growth-read-job.log.")
    emit(line)
elif accounts["state"] == "refused":
    emit(f"**The accounts figures were not read:** `{accounts['name']}` was found but refused ({accounts['reason']}).")
else:
    emit("**The accounts figures were not read:** there is no `accounts-snapshot-<date>-totals.md` dated today or earlier "
         "in the output directory. The scheduled weekly job captures one; this script never reads the production database.")
emit("")
if score_weeks:
    emit("| Week of | Sign-ups | Active accounts | Engaged accounts | Returned within 7 days | Returned within 30 days | "
         "Google clicks | Mobile impressions | iOS visitor-days |")
    emit("| --- |" + " ---: |" * 8)
    for monday in score_weeks:
        days = list(days_between(monday.isoformat(), (monday + datetime.timedelta(days=6)).isoformat()))
        cells = [monday.isoformat()] + account_cells(monday.isoformat()) + [
            series_total("gsc", "daily", days), series_total("gsc", "mobile", days), series_total("traffic", "ios", days)]
        emit("| " + " | ".join(cells) + " |")
else:
    emit("No complete Monday-to-Sunday week lies inside the windows, so there are no rows.")
emit("")
emit("Complete Monday-to-Sunday weeks only, newest last. Accounts leave out admin accounts and count what still exists. "
     "Active: visited on at least 2 different days in the 28 days ending that Sunday. "
     "Engaged: active, and also saved, followed or had a calendar link read in those days; "
     "a plus sign means more accounts may qualify but the stored reads cannot show it. "
     "Returned: of the accounts that signed up that week and can be measured, those that came back on a later day within 7 or 30 days. "
     "iOS visitor-days are a trend for real visits, not an audience size, and include the owner's phone.")
emit("")
emit("No cell is a zero unless zero was measured. \"Not recorded\": no activity record covers that time. "
     "\"Too new\": the 7 or 30 days are not over. \"Partly recorded\": recording covers only part of the 28 days, so the figure is too low. "
     "\"Not read\": there is no doc for that week, or it was refused. "
     "\"Not captured\": the snapshot doc was written before it held that series. "
     "\"No days served\": the source returned no day of that week.")
emit("")

if score_weeks:
    emit("### What visitors did")
    emit("")
    if accounts["state"] != "ok":
        emit("**The visitor actions were not read:** they come from the accounts totals doc, which was not read.")
    elif accounts["data"]["actions"]["state"] == "missing":
        emit(f"**The visitor actions were not read:** `{accounts['name']}` was written before it held them.")
    elif accounts["data"]["actions"]["state"] == "refused":
        emit(f"**The visitor actions were not read:** the table in `{accounts['name']}` was refused ({accounts['data']['actions']['reason']}).")
    else:
        emit(f"From `{accounts['name']}`, like the accounts figures above. A week that doc does not cover says \"not read\".")
    emit("")
    emit("| Week of | " + " | ".join(ACTIONS_COLUMNS.values()) + " |")
    emit("| --- |" + " ---: |" * len(ACTIONS_COLUMNS))
    for monday in score_weeks:
        emit("| " + " | ".join([monday.isoformat()] + action_cells(monday.isoformat())) + " |")
    emit("")
    emit("Totals of actions by all visitors, not of people, with the part from signed-in visitors in brackets. "
         "Signed-out totals can include scripts. Actions by signed-in admin accounts are not counted. "
         "Ticket links: shown only when an affiliate partner is set up for the seller or the show is free, so few are shown without a partner. "
         "Music players: only those a visitor opens from a show in a list; pages that draw players already open count nothing. "
         "\"Not recorded\": no action was recorded in that week. "
         "\"Partly recorded\": recording began in that week, or nothing has been recorded since a day in it, so its totals can be too low.")
    emit("")

# --- Headline figures ------------------------------------------------------

emit("## Headline figures")
emit("")
if len(compared) == 2:
    emit(f"Read from `{previous['gsc']['name']}` and `{previous['traffic']['name']}` for the previous window, "
         f"and `{current['gsc']['name']}` and `{current['traffic']['name']}` for this one.")
else:
    absent = [(f"`{w['name']}`", f"`scripts/{kind}-snapshot.sh`")
              for kind, w in (("gsc", previous["gsc"]), ("traffic", previous["traffic"])) if w["state"] == "missing"]
    emit(f"Previous window: not compared, because {' and '.join(name for name, _ in absent)} "
         f"{'is' if len(absent) == 1 else 'are'} not in the output directory. "
         f"Read from `{current['gsc']['name']}` and `{current['traffic']['name']}`. "
         f"To compare, run {' and '.join(script for _, script in absent)} with --since {prev_since} --until {prev_until} "
         "and the same --out, delete this read, and run the wrapper again.")
for w in weekly:
    for source in (w["gsc"], w["traffic"]):
        if source["state"] == "refused":
            emit("")
            emit(f"**`{source['name']}` was found but not read ({source['reason']}),** so its figures below say \"not read\".")
emit("")


def headline_column(w):
    column = {}
    gsc, traffic = w["gsc"], w["traffic"]
    if gsc["state"] == "ok":
        g = gsc["data"]
        column["clicks"] = str(g["clicks"])
        column["impressions"] = str(g["impressions"])
        column["ctr"] = "n/a" if g["ctr"] == NO_VALUE else g["ctr"] + "%"
        column["position"] = "n/a" if g["position"] == NO_VALUE else g["position"]
        column["served"] = f"{len(g['daily'])} of {(D(w['until']) - D(w['since'])).days + 1}"
    else:
        column.update(dict.fromkeys(GSC_CELLS + ("served",), not_read_cell(gsc)))
    # The visitor cells use the weekly table's rules over the whole window, so
    # the weekly rows add up to them.
    cells = figures([w], list(days_between(w["since"], w["until"])))
    column.update({key: cells[key] for key in ("all", "kept", "segments", "per_visit", "ratio")})
    column["mark"] = f"**above {ratio_mark}**" if cells["above"] else ""
    return column


columns = [headline_column(w) for w in compared]
labels = [("clicks", "Search Console clicks"),
          ("impressions", "Search Console impressions"),
          ("ctr", "CTR"),
          ("position", "Average position"),
          ("served", "Search Console days served"),
          ("all", "google.com-referred visitor-days, all segments"),
          ("kept", "google.com-referred visitor-days, left-out segments removed (quote this one)"),
          ("segments", "The left-out segments"),
          ("per_visit", "Pages per visit, left-out segments removed"),
          ("ratio", "Left-out-removed visitor-days per click (days in both series)"),
          ("mark", f"Ratio above {ratio_mark}")]
emit("| Measure | " + " | ".join(f"{w['since']} → {w['until']}" for w in compared) + " |")
emit("| --- |" + " ---: |" * len(compared))
for key, label in labels:
    emit(f"| {label} | " + " | ".join(c[key] for c in columns) + " |")
emit("")
emit("The Search Console rows down to Average position are the gsc doc's own totals as it prints them; "
     "the visitor rows and the per-click row are summed from the daily tables, by the weekly table's rules.")
emit("")
for w in weekly:
    if w["traffic"]["state"] == "ok":
        t = w["traffic"]["data"]
        line = f"Filters, {w['since']} → {w['until']}: all segments {code(t['filter'])}"
        line += f"; left-out segments removed {code(t['kept']['filter'])}." if t["kept"] else "; this capture predates the left-out-segments split."
        emit(line)
        emit("")
if len(weekly) == 2 and all(w["traffic"]["state"] == "ok" for w in weekly):
    a, b = (w["traffic"]["data"] for w in weekly)
    if a["filter"] != b["filter"] or (a["kept"] and b["kept"] and a["kept"]["filter"] != b["kept"]["filter"]):
        emit("**The two windows' google.com filters differ, so their visitor figures do not compare.**")
        emit("")

# --- Weekly series ---------------------------------------------------------

emit("## Weekly series")
emit("")
emit("One row per Monday-to-Sunday week across "
     + ("both windows" if len(weekly) == 2 else "this window") + ". "
     "A week with fewer than seven days inside the windows is labelled with its day count. "
     "Clicks to Position come from the Search Console daily series; Position is weighted by impressions. "
     "Visitor-days come from the traffic doc's google.com daily tables: all segments, the left-out segments "
     "removed (the figure to quote), and the segments themselves (all minus removed, on days both series have). "
     "A count carrying \"(n of m days)\" is short of served days, typically the Search Console lag. "
     f"Per click divides the removed figure by clicks over the days present in both series only. "
     f"A complete week whose per-click figure is above {ratio_mark} is marked, as is a week with visitors and no clicks: "
     "search visits and clicks should track each other, so a mark means the visitor series is counting visits Search Console does not. "
     "Before quoting a marked week, compare the traffic doc's by-operating-system table with the previous window's, "
     "or query that week by operating system in Vercel. "
     "Day boundaries differ: the Search Analytics API states its dates in Pacific time (UTC-7 or UTC-8), and the visitor "
     "series is bucketed by UTC day, so each day pairs clicks and visits seven or eight hours apart. "
     "A per-click figure within a few percent of the mark can sit on either side of it for that reason alone.")
emit("")
emit("| Week of | Window | Clicks | Impressions | CTR | Position | Visitor-days, all | Left-out segments removed | The segments | Per day, removed | Pages per visit, removed | Per click | Mark |")
emit("| --- | --- |" + " ---: |" * 10 + " --- |")
first_day, last_day = weekly[0]["since"], current["until"]
monday = D(first_day) - datetime.timedelta(days=D(first_day).weekday())
while monday <= D(last_day):
    week = [d for d in days_between(monday.isoformat(), (monday + datetime.timedelta(days=6)).isoformat())
            if first_day <= d <= last_day]
    label = monday.isoformat() + ("" if len(week) == 7 else f" ({len(week)} days)")
    if all(d >= since for d in week):
        which = "this"
    elif all(d <= prev_until for d in week):
        which = "previous"
    else:
        which = "both"
    cells = figures(weekly, week)
    mark = f"**above {ratio_mark}**" if len(week) == 7 and cells["above"] else ""
    emit(f"| {label} | {which} | {cells['clicks']} | {cells['impressions']} | {cells['ctr']} | {cells['position']} | "
         f"{cells['all']} | {cells['kept']} | {cells['segments']} | {cells['per_day']} | {cells['per_visit']} | "
         f"{cells['ratio']} | {mark} |")
    monday += datetime.timedelta(days=7)
emit("")

# --- Google Search Status incidents ----------------------------------------

emit("## Google Search Status incidents overlapping the window")
emit("")


def parse_time(value):
    # fromisoformat reads a trailing "Z" only from Python 3.11.
    moment = datetime.datetime.fromisoformat(value[:-1] + "+00:00" if value.endswith("Z") else value)
    if moment.tzinfo is None:
        raise ValueError("no offset")
    return moment.astimezone(datetime.timezone.utc)


def clean(text):
    """Third-party text as one line of a code span: no control or invisible characters."""
    return re.sub(r"[\x00-\x1f\x7f-\x9f\u00ad\u061c\u180e\u200b-\u200f\u2028\u2029\u202a-\u202e\u2060-\u206f"
                  r"\ud800-\udfff\ufeff\ufff9-\ufffb\U000e0000-\U000e007f]", " ", text)


def cell_code(text):
    # Inside a table a pipe ends the cell even within a code span, unless
    # escaped; GFM removes the escape when it renders the span. A backslash
    # already before the pipe would pair with the escape's backslash in some
    # renderers and leave the pipe live, so a space parts them.
    return re.sub(r"\\(?=\|)", r"\\ ", code(clean(text))).replace("|", "\\|")


# Every feed string in the updates table is cut, so the doc's size stays in
# step with the feed's even though an entry's name repeats on each of its rows.
# An update's text is the point of the table, so its cut sits above every text
# the feed has carried (547 characters at the longest when this was set); the
# name and the status are labels and get the shorter cut.
UPDATE_TEXT_LIMIT = 600
UPDATE_LABEL_LIMIT = 200


def cut_cell(text, limit=UPDATE_LABEL_LIMIT):
    if len(text) <= limit:
        return cell_code(text)
    return (cell_code(text[:limit])
            + f" (cut; {len(text)} characters in all; the full text is on the Search Status Dashboard)")


def stamp(moment):
    return f"{moment:%Y-%m-%d %H:%M}"


def status_cell(status):
    # Status is not part of the shape the section requires, so a status of an
    # unknown type is reported as such rather than as one Google did not give.
    if status is None or status == "":
        return "none given"
    return cut_cell(status) if isinstance(status, str) else "status of an unknown type"


def update_history(item):
    """An entry's updates, oldest first, as (when, status as given, text)."""
    updates = item.get("updates", [])
    if not isinstance(updates, list) or not all(
            isinstance(u, dict) and isinstance(u.get("when"), str) and isinstance(u.get("text"), str)
            for u in updates):
        raise ValueError("an entry's updates are not a list of objects with string when and text")
    # The feed lists updates newest first; reversing before the stable sort
    # keeps two updates with the same time oldest first too.
    history = ((parse_time(u["when"]), u.get("status"), u["text"]) for u in reversed(updates))
    return sorted(history, key=lambda u: u[0])


incidents = None
if feed_state == "ok":
    try:
        with open(feed_path, encoding="utf-8") as handle:
            feed = json.load(handle)
        if not isinstance(feed, list):
            raise ValueError("not a list")
        incidents = []
        for item in feed:
            if not isinstance(item, dict) or not isinstance(item.get("external_desc"), str) \
                    or not isinstance(item.get("begin"), str) or not isinstance(item.get("end"), (str, type(None))):
                raise ValueError("an entry lacks external_desc, begin or end")
            begin = parse_time(item["begin"])
            end = parse_time(item["end"]) if item.get("end") else None
            incidents.append({"begin": begin, "end": end, "name": item["external_desc"],
                              "history": update_history(item)})
    # Anything the feed's content can raise (bad JSON, bad dates, dates out of
    # range, deep nesting) makes it unreadable, never a failed run.
    except Exception as exc:
        feed_state = f"its body is not the incident list this script reads: {type(exc).__name__}: {str(exc)[:120]}"
        incidents = None
if incidents is None:
    emit(f"**Unreadable:** `{feed_url}` could not be read ({code(clean(feed_state))}), so this section lists nothing. "
         "Read the Search Status Dashboard by hand.")
else:
    start = datetime.datetime.fromisoformat(since + "T00:00:00+00:00")
    stop = datetime.datetime.fromisoformat(until + "T00:00:00+00:00") + datetime.timedelta(days=1)
    overlapping = sorted((i for i in incidents if i["begin"] < stop and (i["end"] is None or i["end"] >= start)),
                         key=lambda i: i["begin"])
    emit(f"From `{feed_url}`, read {today}; times are UTC.")
    emit("")
    if not overlapping:
        emit(f"The feed was read and none of its {len(incidents)} incidents overlaps this window.")
    else:
        emit("An entry's first update can be a preannouncement, and Google can post an update days after the date it "
             "reports, so an entry's stated start need not be its release: once Google has posted them, the release and completion "
             "dates are in its updates, quoted from the feed and listed oldest first in the second table, as a date an "
             "update's text names or, where a release update's text names none, as that update's posting time; an entry "
             "whose updates hold only a preannouncement has posted no release yet.")
        emit("")
        emit("| Incident | Stated start | Stated end |")
        emit("| --- | --- | --- |")
        for i in overlapping:
            emit(f"| {cell_code(i['name'])} | {stamp(i['begin'])} | {stamp(i['end']) if i['end'] else 'no end recorded'} |")
        emit("")
        emit("| Incident | Update posted | Status | Text |")
        emit("| --- | --- | --- | --- |")
        for i in overlapping:
            name = cut_cell(i["name"])
            if not i["history"]:
                emit(f"| {name} |  |  | no updates are listed |")
            for when, status, text in i["history"]:
                emit(f"| {name} | {stamp(when)} | {status_cell(status)} | {cut_cell(text, UPDATE_TEXT_LIMIT)} |")
emit("")

# --- Production promotes -----------------------------------------------------

emit("## Production promotes inside the window")
emit("")
promotes = None
skipped = 0
if tags_state == "ok":
    try:
        tags = {}
        with open(tags_path, encoding="utf-8") as handle:
            for line in handle:
                if not line.strip():
                    continue
                match = re.fullmatch(r"([0-9a-f]{40})\trefs/tags/(prod-[^\s^]+)(\^\{\})?", line.rstrip("\n"))
                if not match:
                    raise ValueError("a line is not <sha> TAB refs/tags/<name>")
                sha, name, peeled = match.groups()
                if peeled or name not in tags:
                    tags[name] = sha
        promotes = []
        for name, sha in tags.items():
            scheme = re.fullmatch(r"prod-([0-9]{4}-[0-9]{2}-[0-9]{2})\.([1-9][0-9]?)", name)
            if not scheme:
                skipped += 1
                continue
            if since <= scheme.group(1) <= until:
                promotes.append((scheme.group(1), int(scheme.group(2)), name, sha))
        promotes.sort()
    except Exception as exc:
        tags_state = f"its output is not a tag list: {type(exc).__name__}: {str(exc)[:120]}"
        promotes = None
if promotes is None:
    emit(f"**Unreadable:** the prod-* tags could not be read ({code(clean(tags_state))}), so this section lists nothing. "
         "The release log lists every promote.")
else:
    emit(f"From the prod-* tags on origin (`git ls-remote`), read {today}. A tag's date is the UTC day of the push.")
    emit("")
    if not promotes:
        emit(f"The tags were read and no promote is dated {since} → {until}.")
    else:
        emit("| Tag | Date | Commit |")
        emit("| --- | --- | --- |")
        for day, _, name, sha in promotes:
            emit(f"| `{name}` | {day} | `{sha[:9]}` |")
    if skipped:
        emit("")
        emit(f"{skipped} prod-* tag(s) outside the prod-YYYY-MM-DD.N scheme were left out.")
emit("")

print("\n".join(out), end="")
PY

# `mv -n` never overwrites, so a read that appeared mid-run stays as it was and
# the staged copy left behind is detected.
mv -n "$WORK_DIR/$DOC_NAME" "$OUT_DIR/$DOC_NAME" || die "could not write the read to $OUT_DIR"
[ -e "$WORK_DIR/$DOC_NAME" ] && read_exists "$OUT_DIR/$DOC_NAME appeared during the run; refusing to overwrite it"

echo "growth-read: wrote ${OUT_DIR}/${DOC_NAME}" >&2
echo "${OUT_DIR}/${DOC_NAME}"
[ -e "$WORK_DIR/refused" ] && exit "$EXIT_DOC_REFUSED"
exit 0
