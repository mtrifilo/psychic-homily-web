#!/usr/bin/env bash
#
# accounts-snapshot.sh: a read-only snapshot of accounts, their marks and their
# activity, written as a dated record for the growth read.
#
# WHY THIS EXISTS
# ---------------
# "How is user growth going" has a search half (gsc-snapshot.sh,
# traffic-snapshot.sh) and an accounts half. The admin analytics endpoints
# cannot answer the accounts half: they count every users and user_bookmarks
# row, admin accounts included, and admin accounts hold almost all saves. This
# script runs one fixed set of SELECTs that leave admin accounts out, so two
# reads a month apart ask the same questions. The answers count the rows that
# exist at the read: purged accounts and removed marks drop out of the months
# they belonged to, and the doc says so.
#
# Usage:
#   scripts/accounts-snapshot.sh --production [--expect-project NAME] [--totals-only] [--out DIR]
#   scripts/accounts-snapshot.sh --database-url-env NAME [--totals-only] [--out DIR]
#
#   --production            Read production's Postgres. The URL comes from
#                           `railway variables --json -s Postgres -e production`
#                           (key DATABASE_PUBLIC_URL), so run it from a directory
#                           linked to the Railway project. Railway must report
#                           the production environment; the project it reports
#                           is printed and written to the doc. The session is
#                           always encrypted: sslmode require by default, and
#                           the stronger of the URL's sslmode and the caller's
#                           PGSSLMODE applies (verify-ca, verify-full). The
#                           owner's standing approval covers one production
#                           read: the scheduled Thursday growth read, with
#                           --totals-only. Any other happens only on the
#                           owner's word, in the session that holds it.
#                           Dispatched agents never pass this.
#   --expect-project NAME   With --production: stop before any connection unless
#                           Railway reports exactly this project. For a run
#                           nobody watches, where the printed target line would
#                           go unread.
#   --database-url-env NAME Read the database whose postgres:// URL is in the
#                           environment variable NAME (only the name is given,
#                           so the URL never reaches argv).
#   --totals-only           Leave out the one table with a row per account. Its
#                           query is not sent, so no account id is read, and
#                           the doc is accounts-snapshot-<YYYY-MM-DD>-totals.md.
#   --out DIR               Directory for accounts-snapshot-<YYYY-MM-DD>.md.
#                           Default: docs/research relative to the repo root.
#                           docs/ is gitignored and removed with a worktree, so
#                           the default is refused in a linked worktree; pass
#                           --out there.
#
# Exactly one target is required; there is no default target.
#
# Guarantees:
#   - Read-only by construction: the session starts with
#     default_transaction_read_only=on and a 20 second statement timeout, and
#     every query is a SELECT (some open with a WITH list of SELECTs), run in one
#     read-only repeatable-read transaction so the tables agree with each other.
#   - The URL is parsed into PGHOST, PGPORT, PGUSER, PGPASSWORD and PGDATABASE,
#     exported only to psql; no URL, user or password is passed as an argument,
#     printed (also under bash -x or -v), or written to the doc. Only the host
#     and port are printed (to stderr), and the doc names the kind of target,
#     never the host. Of the caller's PG* variables only the TLS ones are kept.
#     It is also not exported under bash -a, and git never sees it or the URL.
#   - No personal column is selected. Email appears only inside a count of
#     plus-addressed accounts.
#   - The doc's name carries the UTC date of the read. An existing doc is never
#     overwritten, and a failed read writes nothing.
#   - A figure nothing recorded is printed as not_recorded, never as zero.
#     user_active_days, signup_step_counts and visitor_action_counts may each be
#     absent, empty or filled.
#
# The weekly table, for scripts: the line WEEKLY_MARKER stands alone directly
# above a blank line and a Markdown table with one row per complete Monday week,
# oldest first. Find columns by name in its header row. week_start is a date;
# week_days and window_days are full, partial or none; every other cell is a
# whole number, not_recorded or too_new. Change the version in the marker when
# a column is renamed, removed or changes meaning.
#
# The visitor actions table follows the same rules under ACTIONS_MARKER, with
# the same weeks: week_start, two columns per action (the total, and
# <total>_signed_in, the part of it from signed-in visitors) and week_days. Its
# figures are whole numbers, or all not_recorded when week_days is none.
#
# The final stdout line is the path written.
#
# Requires: bash, python3, psql; railway for --production.

# A trace (xtrace) or an echo of each line run (verbose) could print the
# credential, and export-all (allexport) would hand it to every child process,
# so all three are off whatever the caller passed (bash -x, -v, -a, SHELLOPTS).
set +xva
set -euo pipefail

RAILWAY_SERVICE="Postgres"
RAILWAY_ENVIRONMENT="production"
RAILWAY_URL_KEY="DATABASE_PUBLIC_URL"

# Libpq TLS settings a caller may set. Every other PG* variable is cleared, so
# nothing else from the caller's environment can change the target or the
# session.
TLS_PASSTHROUGH=(PGSSLMODE PGCHANNELBINDING PGREQUIREAUTH PGSSLROOTCERT)
# The production URL reaches a public proxy, so a production session is always
# encrypted: require by default, and only a stronger mode (verify-ca,
# verify-full) from the URL or the caller is accepted.
PRODUCTION_DEFAULT_SSLMODE="require"

# Startup options for the session. The backslash keeps the space inside the
# isolation level's value (libpq's PGOPTIONS escaping). TimeZone=UTC makes every
# ::date and month bucket a UTC one.
STATEMENT_TIMEOUT=20s
SESSION_OPTIONS="-c default_transaction_read_only=on -c statement_timeout=$STATEMENT_TIMEOUT -c TimeZone=UTC -c default_transaction_isolation=repeatable\\ read"
CONNECT_TIMEOUT_SECONDS=10

# The queries psql runs, in feed order; each name is also the stem of its TSV.
SECTIONS=(totals created_per_month recent_accounts marks_per_month active_per_month admin_marks
  recording weekly activity_now returned calendar_links notifications signup_steps visitor_actions)

# Complete Monday weeks in the weekly tables.
WEEKS=12
# "Active" is a visit on at least ACTIVE_DAYS different UTC days in a window of
# WINDOW_DAYS days (four Monday weeks).
WINDOW_DAYS=28
ACTIVE_DAYS=2
WEEKLY_MARKER='<!-- accounts-weekly v1 -->'
ACTIONS_MARKER='<!-- visitor-actions-weekly v1 -->'
# action:column, one per action the backend records
# (backend/internal/services/visitoractions; the self-test compares them).
ACTION_COLUMNS=(ticket_click:ticket_links_clicked music_play:list_players_opened
  share:pages_shared calendar_add:calendar_adds listen_link_click:listen_links_clicked)

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

note() {
  printf 'accounts-snapshot: %s\n' "$1" >&2
}

die() {
  note "$1"
  exit 1
}

usage() {
  cat <<'USAGE'
A read-only snapshot of accounts, their marks and their activity, written as a
dated record.

Usage:
  scripts/accounts-snapshot.sh --production [--expect-project NAME] [--totals-only] [--out DIR]
  scripts/accounts-snapshot.sh --database-url-env NAME [--totals-only] [--out DIR]

  --production            Read production's Postgres through the Railway CLI.
                          Only on the owner's word, which stands for the
                          scheduled Thursday job with --totals-only; never from
                          a dispatched agent.
  --expect-project NAME   With --production: stop before connecting unless
                          Railway reports this project.
  --database-url-env NAME Read the database whose postgres:// URL is in the
                          environment variable NAME.
  --totals-only           Leave out the table with a row per account.
  --out DIR               Output directory. Default: docs/research at the repo
                          root (gitignored, absent from worktrees).

Exactly one of --production and --database-url-env is required.
USAGE
}

# An argument is echoed only when it is shaped like a flag, so a URL pasted as
# an argument by mistake is never printed back.
describe_arg() {
  if [[ "$1" =~ ^--[a-z][a-z-]*$ ]]; then
    printf "'%s'" "$1"
  else
    printf 'an argument (not shown)'
  fi
}

require_value() {
  case "${2:-}" in
    '' | --*) die "$1 requires a value" ;;
  esac
}

PRODUCTION=0
TOTALS_ONLY=0
URL_ENV_NAME=""
EXPECT_PROJECT=""
OUT_DIR=""
while [ $# -gt 0 ]; do
  case "$1" in
    --production)
      PRODUCTION=1
      shift
      ;;
    --totals-only)
      TOTALS_ONLY=1
      shift
      ;;
    --expect-project)
      require_value --expect-project "${2:-}"
      [[ "$2" =~ ^[A-Za-z0-9._-]+$ ]] || die "--expect-project takes a Railway project name (letters, digits, dot, underscore, hyphen)"
      EXPECT_PROJECT="$2"
      shift 2
      ;;
    --database-url-env)
      require_value --database-url-env "${2:-}"
      [ -z "$URL_ENV_NAME" ] || die "--database-url-env is given twice"
      URL_ENV_NAME="$2"
      shift 2
      ;;
    --out)
      require_value --out "${2:-}"
      # A URL pasted here would be printed back and created as directories.
      case "$2" in
        *://* | *:*@*) die "--out takes a directory, and that value looks like a URL (not shown)" ;;
      esac
      OUT_DIR="$2"
      shift 2
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *) die "unknown argument: $(describe_arg "$1"); see --help" ;;
  esac
done

if [ "$PRODUCTION" -eq 1 ] && [ -n "$URL_ENV_NAME" ]; then
  die "--production and --database-url-env are exclusive; pass exactly one target"
fi
if [ "$PRODUCTION" -eq 0 ] && [ -z "$URL_ENV_NAME" ]; then
  usage >&2
  die "a target is required: pass --production or --database-url-env NAME"
fi
if [ -n "$URL_ENV_NAME" ] && ! [[ "$URL_ENV_NAME" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]]; then
  die "--database-url-env takes the NAME of an environment variable (letters, digits, underscore), not its value"
fi

if [ -n "$EXPECT_PROJECT" ] && [ "$PRODUCTION" -eq 0 ]; then
  die "--expect-project goes with --production"
fi

required=(python3 psql)
[ "$PRODUCTION" -eq 1 ] && required+=(railway)
for bin in "${required[@]}"; do
  command -v "$bin" >/dev/null 2>&1 || die "$bin not found on PATH"
done

# --- Output path, settled before any credential is read ----------------------

if [ -z "$OUT_DIR" ]; then
  # The URL variable is dropped for git here; it is unset for good once read.
  REPO_ROOT="$(
    if [ -n "$URL_ENV_NAME" ]; then unset -v "$URL_ENV_NAME"; fi
    git rev-parse --show-toplevel 2>/dev/null
  )" \
    || die "not inside a git checkout, so there is no default output directory; pass --out DIR"
  # A linked worktree's gitignored docs/ is deleted with the worktree, and the
  # record with it.
  [ -d "$REPO_ROOT/.git" ] \
    || die "$REPO_ROOT is a linked worktree, whose docs/ is removed with it; pass --out DIR (the main checkout's docs/research)"
  OUT_DIR="$REPO_ROOT/docs/research"
fi
while [ "${OUT_DIR}" != "${OUT_DIR%/}" ] && [ -n "${OUT_DIR%/}" ]; do
  OUT_DIR="${OUT_DIR%/}"
done

# One clock read names the doc and dates its contents, so they cannot straddle
# midnight UTC.
READ_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
READ_DATE="${READ_AT%%T*}"
[[ "$READ_DATE" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ ]] || die "date did not print a UTC date"
DOC_NAME="accounts-snapshot-${READ_DATE}.md"
if [ "$TOTALS_ONLY" -eq 1 ]; then
  # A name of its own, so a scheduled totals read never blocks a full read on
  # the same day.
  DOC_NAME="accounts-snapshot-${READ_DATE}-totals.md"
  kept=()
  for section in "${SECTIONS[@]}"; do
    [ "$section" = recent_accounts ] || kept+=("$section")
  done
  SECTIONS=("${kept[@]}")
fi
DOC_PATH="$OUT_DIR/$DOC_NAME"
if [ -e "$DOC_PATH" ] || [ -L "$DOC_PATH" ]; then
  die "$DOC_PATH already exists; records are never overwritten, so read that one or move it aside"
fi
mkdir -p "$OUT_DIR" || die "could not create the output directory $OUT_DIR"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/accounts-snapshot.XXXXXX")" || die "could not create a temporary directory"
STAGE=""
cleanup() {
  rm -rf "$WORK"
  if [ -n "$STAGE" ]; then rm -f "$STAGE"; fi
}
trap cleanup EXIT

# --- Connection settings -------------------------------------------------------

# Reads one postgres:// URL and prints NUL-terminated name and value pairs
# (PGHOST, PGPORT, PGUSER, PGDATABASE, and PGPASSWORD, PGSSLMODE and
# RAILWAY_PROJECT when present), then the pair END ok. Nothing it prints is
# run as shell code. Mode `env NAME` reads the URL from that environment
# variable; mode
# `railway ENVIRONMENT KEY` reads `railway variables --json` from stdin, refuses
# any environment but ENVIRONMENT, and takes the URL from KEY. The URL arrives
# through the environment or stdin, never argv, and no message quotes it or any
# part of it but the host.
PARSE_URL='
import json, os, re, sys
from urllib.parse import parse_qsl, unquote, urlsplit

def fail(message):
    sys.stderr.write("accounts-snapshot: " + message + "\n")
    sys.exit(1)

def printable(text):
    return re.sub(r"[^A-Za-z0-9 ._:/@-]", "?", str(text))[:80]

out = {}
mode = sys.argv[1]
if mode == "env":
    where = "the URL in $" + sys.argv[2]
    url = os.environ.get(sys.argv[2], "")
else:
    want_environment, key = sys.argv[2], sys.argv[3]
    where = key
    try:
        data = json.load(sys.stdin)
    except ValueError:
        fail("railway variables did not return JSON")
    if not isinstance(data, dict):
        fail("railway variables did not return a JSON object")
    # Every Railway call names the environment; checking what came back catches
    # a CLI that resolved a different one anyway.
    reported = data.get("RAILWAY_ENVIRONMENT_NAME")
    if reported != want_environment:
        fail("railway reported environment %s, not %s; nothing was read" % (
            printable(reported) if isinstance(reported, str) else "none", want_environment))
    url = data.get(key)
    if not isinstance(url, str) or not url:
        fail("railway variables carry no %s" % key)
    project = data.get("RAILWAY_PROJECT_NAME")
    out["RAILWAY_PROJECT"] = printable(project) if isinstance(project, str) and project else "(not reported)"

if not isinstance(url, str):
    fail(where + " is not a string")
try:
    url.encode("utf-8")
except UnicodeEncodeError:
    fail(where + " is not valid UTF-8")
if any(ord(c) < 0x21 or ord(c) == 0x7F for c in url):
    fail(where + " holds whitespace or a control character")
try:
    parts = urlsplit(url)
    port = parts.port
except ValueError:
    fail(where + " could not be parsed (check its host and port)")
if parts.scheme not in ("postgres", "postgresql"):
    fail(where + " is not a postgres:// or postgresql:// URL")
host = parts.hostname or ""
if not re.fullmatch(r"[a-z0-9][a-z0-9.-]*|[0-9a-f:.]+", host):
    fail(where + " has no host, or more than one, or a host with characters other than letters, digits, dots and hyphens")
if port is not None and not 1 <= port <= 65535:
    fail(where + " has a port outside 1 to 65535")
if parts.fragment:
    fail(where + " carries a fragment")

def decode(raw, what):
    try:
        value = unquote(raw, errors="strict")
    except UnicodeDecodeError:
        fail(where + " has a " + what + " that is not UTF-8 once percent-decoded")
    if "\x00" in value:
        fail(where + " has a " + what + " holding a NUL byte")
    return value

user = decode(parts.username or "", "user")
if not user:
    fail(where + " names no user")
password = decode(parts.password or "", "password")
path = parts.path
if not path.startswith("/") or "/" in path[1:] or len(path) < 2:
    fail(where + " names no database, or more than one path segment")
database = decode(path[1:], "database name")

sslmode = ""
try:
    query = parse_qsl(parts.query, keep_blank_values=True, strict_parsing=bool(parts.query))
except ValueError:
    fail(where + " has a query string that could not be parsed")
for name, value in query:
    if name != "sslmode":
        shown = name if re.fullmatch(r"[A-Za-z_]{1,40}", name) else "(not shown)"
        fail(where + " carries the query parameter " + shown + "; only sslmode is supported")
    if value not in ("disable", "allow", "prefer", "require", "verify-ca", "verify-full"):
        fail(where + " has an sslmode libpq does not accept")
    sslmode = value

out["PGHOST"] = host
out["PGPORT"] = str(port or 5432)
out["PGUSER"] = user
out["PGDATABASE"] = database
if password:
    out["PGPASSWORD"] = password
if sslmode:
    out["PGSSLMODE"] = sslmode
out["END"] = "ok"
for name, value in out.items():
    sys.stdout.buffer.write(name.encode() + b"\0" + value.encode("utf-8") + b"\0")
'

# parse_url_from <mode> <args...>: runs the parser and stores each pair as
# CONN_<name>, a shell variable that is not exported. Fails unless the parser
# finished (the END pair), so a parser that died midway is not half-applied.
parse_url_from() {
  local name value finished=0
  while IFS= read -r -d '' name && IFS= read -r -d '' value; do
    case "$name" in
      END) finished=1 ;;
      PGHOST | PGPORT | PGUSER | PGPASSWORD | PGDATABASE | PGSSLMODE | RAILWAY_PROJECT)
        printf -v "CONN_$name" '%s' "$value"
        ;;
      *) die "internal: the URL parser printed an unexpected setting" ;;
    esac
  done
  [ "$finished" -eq 1 ] || exit 1
}

# unset first drops an export flag a caller's environment may have put on these
# names, so the values stored below stay unexported.
unset CONN_PGHOST CONN_PGPORT CONN_PGUSER CONN_PGPASSWORD CONN_PGDATABASE CONN_PGSSLMODE CONN_RAILWAY_PROJECT
CONN_PGPASSWORD=""
CONN_PGSSLMODE=""
CONN_RAILWAY_PROJECT=""
if [ "$PRODUCTION" -eq 1 ]; then
  # Railway's own stderr is not shown: it is not ours to vouch for.
  railway_json="$(railway variables --json -s "$RAILWAY_SERVICE" -e "$RAILWAY_ENVIRONMENT" 2>/dev/null)" \
    || die "railway variables failed for service $RAILWAY_SERVICE in $RAILWAY_ENVIRONMENT; check 'railway whoami' and that this directory is linked to the project ('railway status')"
  parse_url_from < <(printf '%s' "$railway_json" | python3 -I -c "$PARSE_URL" railway "$RAILWAY_ENVIRONMENT" "$RAILWAY_URL_KEY")
  unset railway_json
  # The CLI answers for whatever project this directory or a token selects.
  if [ -n "$EXPECT_PROJECT" ] && [ "$CONN_RAILWAY_PROJECT" != "$EXPECT_PROJECT" ]; then
    die "railway reported project $CONN_RAILWAY_PROJECT, not $EXPECT_PROJECT; nothing was read"
  fi
else
  [ -n "${!URL_ENV_NAME:-}" ] || die "the environment variable $URL_ENV_NAME is unset or empty"
  parse_url_from < <(python3 -I -c "$PARSE_URL" env "$URL_ENV_NAME")
  # psql needs only the settings above, so the URL does not follow it.
  unset -v "$URL_ENV_NAME"
fi

# The caller's TLS settings are kept, every other PG* variable is cleared.
while IFS= read -r name; do
  case " ${TLS_PASSTHROUGH[*]} " in
    *" $name "*) ;;
    *) unset -v "$name" ;;
  esac
done < <(compgen -e | grep '^PG' || true)
# sslmode_strength <mode>: 0 for a mode that allows an unencrypted session
# (or an unknown spelling), then require < verify-ca < verify-full.
sslmode_strength() {
  case "$1" in
    require) echo 1 ;;
    verify-ca) echo 2 ;;
    verify-full) echo 3 ;;
    *) echo 0 ;;
  esac
}

# Production takes the stronger of the URL's sslmode and the caller's, require
# when neither is set, and refuses anything weaker than require. Elsewhere an
# sslmode in the URL wins over the caller's.
if [ "$PRODUCTION" -eq 1 ]; then
  sslmode="${PGSSLMODE:-}"
  if [ -n "$CONN_PGSSLMODE" ] && [ "$(sslmode_strength "$CONN_PGSSLMODE")" -ge "$(sslmode_strength "$sslmode")" ]; then
    sslmode="$CONN_PGSSLMODE"
  fi
  [ -n "$sslmode" ] || sslmode="$PRODUCTION_DEFAULT_SSLMODE"
  [ "$(sslmode_strength "$sslmode")" -ge 1 ] \
    || die "a production read must be encrypted, but sslmode is $sslmode (from the URL or PGSSLMODE); use require, verify-ca or verify-full"
  export PGSSLMODE="$sslmode"
  [ "${PGCHANNELBINDING:-}" != "disable" ] \
    || die "a production read refuses PGCHANNELBINDING=disable; unset it or use prefer or require"
elif [ -n "$CONN_PGSSLMODE" ]; then
  export PGSSLMODE="$CONN_PGSSLMODE"
fi

# From here no variable the caller exported holds the URL or the credential,
# so git (and any hook it runs) sees neither.
script_version="$(git -C "$SCRIPT_DIR" rev-parse --short HEAD 2>/dev/null || true)"
if [ -z "$script_version" ]; then
  script_version="unknown commit"
elif [ -n "$(git -C "$SCRIPT_DIR" status --porcelain -- accounts-snapshot.sh 2>/dev/null)" ]; then
  script_version="$script_version, with local changes"
fi

if [ "$PRODUCTION" -eq 1 ]; then
  note "target: production (Railway project $CONN_RAILWAY_PROJECT, environment $RAILWAY_ENVIRONMENT, service $RAILWAY_SERVICE), host $CONN_PGHOST port $CONN_PGPORT, sslmode ${PGSSLMODE:-prefer}"
  TARGET_LABEL="production (Railway project \`$CONN_RAILWAY_PROJECT\`, environment \`$RAILWAY_ENVIRONMENT\`, service \`$RAILWAY_SERVICE\`, sslmode \`$PGSSLMODE\`)"
else
  note "target: the database in \$$URL_ENV_NAME, host $CONN_PGHOST port $CONN_PGPORT, sslmode ${PGSSLMODE:-prefer}"
  TARGET_LABEL="the database named by the environment variable \`$URL_ENV_NAME\`"
fi

# --- Queries -------------------------------------------------------------------

# Sets the psql variables the sections use, before the first \o. A table that
# does not exist is replaced by a query of the same columns and no rows, so one
# set of statements reads it absent, empty or filled; the has_ variables keep
# absent and empty apart. The dates come from the script's own clock, so the
# doc's name, its windows and its rows agree.
prelude_sql() {
  cat <<SQL
\set read_date '$READ_DATE'
\set weeks '$WEEKS'
\set window_days '$WINDOW_DAYS'
\set active_days '$ACTIVE_DAYS'
SQL
  cat <<'SQL'
SELECT to_regclass('user_active_days') IS NOT NULL AS has_active_days,
       to_regclass('signup_step_counts') IS NOT NULL AS has_step_counts,
       to_regclass('visitor_action_counts') IS NOT NULL AS has_action_counts \gset
\if :has_active_days
\set day_rows 'SELECT user_id, day FROM user_active_days'
\else
\set day_rows 'SELECT NULL::bigint AS user_id, NULL::date AS day WHERE false'
\endif
\if :has_step_counts
\set step_rows 'SELECT day, step, source, count FROM signup_step_counts'
\else
\set step_rows 'SELECT NULL::date AS day, NULL::text AS step, NULL::text AS source, NULL::bigint AS count WHERE false'
\endif
\if :has_action_counts
\set action_rows 'SELECT day, action, signed_in, count FROM visitor_action_counts'
\else
\set action_rows 'SELECT NULL::date AS day, NULL::text AS action, NULL::boolean AS signed_in, NULL::bigint AS count WHERE false'
\endif
SQL
}

# The complete Monday weeks of the weekly tables, as a periods query.
complete_weeks_sql() {
  cat <<'SQL'

  SELECT g.monday::date AS week_start, g.monday::date + 6 AS period_end
  FROM generate_series(date_trunc('week', :'read_date'::date) - :weeks * interval '1 week',
                       date_trunc('week', :'read_date'::date) - interval '1 week',
                       interval '1 week') AS g(monday)
SQL
}

# activity_ctes <periods query>: the WITH list the activity sections share.
# The periods query yields week_start and period_end (dates, both included).
#   bounds    the first and last day any account, admins included, has a row:
#             recording is taken to run between them, so a gap inside is not
#             seen. Both are NULL when nothing was recorded.
#   coverage  per period, whether its own days (week_days) and the window that
#             ends with it (window_days) lie inside the recording. The read date
#             is unfinished, so recording up to the day before it is enough. none
#             means too few recorded days, from any account, for the figure to
#             be other than zero, so it is not_recorded.
#   flags     one row per period and active non-admin account. calendar is a stored
#             calendar read (the first or the last) inside the window.
#             calendar_unplaced is a link read first by the window's end and
#             last after it: only those two instants are stored, so when neither
#             is inside the window, whether another read was is unknown.
activity_ctes() {
  cat <<'SQL'
WITH days AS (:day_rows),
bounds AS (SELECT min(day) AS first_day, max(day) AS last_day FROM days),
accounts AS (SELECT id, created_at::date AS created FROM users WHERE NOT is_admin),
account_days AS (SELECT d.user_id, d.day FROM days d JOIN accounts a ON a.id = d.user_id),
SQL
  printf 'periods AS (%s),\n' "$1"
  cat <<'SQL'
spans AS (
  SELECT week_start, period_end, period_end - (:window_days - 1) AS window_start FROM periods
),
coverage AS (
  SELECT s.week_start, s.period_end, s.window_start, b.first_day, b.last_day,
         CASE WHEN count(DISTINCT d.day) FILTER (WHERE d.day >= s.week_start) = 0 THEN 'none'
              WHEN b.first_day > s.week_start OR b.last_day < least(s.period_end, :'read_date'::date - 1) THEN 'partial'
              ELSE 'full' END AS week_days,
         CASE WHEN count(DISTINCT d.day) < :active_days THEN 'none'
              WHEN b.first_day > s.window_start OR b.last_day < least(s.period_end, :'read_date'::date - 1) THEN 'partial'
              ELSE 'full' END AS window_days
  FROM spans s
  CROSS JOIN bounds b
  LEFT JOIN days d ON d.day BETWEEN s.window_start AND s.period_end
  GROUP BY s.week_start, s.period_end, s.window_start, b.first_day, b.last_day
),
active AS (
  SELECT s.week_start, s.window_start, s.period_end, a.user_id
  FROM spans s
  JOIN account_days a ON a.day BETWEEN s.window_start AND s.period_end
  GROUP BY s.week_start, s.window_start, s.period_end, a.user_id
  HAVING count(DISTINCT a.day) >= :active_days
),
flags AS (
  SELECT v.week_start,
         EXISTS (SELECT 1 FROM user_bookmarks b
                 WHERE b.user_id = v.user_id
                   AND b.created_at >= v.window_start AND b.created_at < v.period_end + 1) AS marked,
         EXISTS (SELECT 1 FROM calendar_tokens t JOIN calendar_feed_reads r ON r.token_id = t.id
                 WHERE t.user_id = v.user_id
                   AND ((r.last_read_at >= v.window_start AND r.last_read_at < v.period_end + 1)
                     OR (r.first_read_at >= v.window_start AND r.first_read_at < v.period_end + 1))) AS calendar,
         EXISTS (SELECT 1 FROM calendar_tokens t JOIN calendar_feed_reads r ON r.token_id = t.id
                 WHERE t.user_id = v.user_id
                   AND r.first_read_at < v.period_end + 1 AND r.last_read_at >= v.period_end + 1) AS calendar_unplaced
  FROM active v
)
SQL
}

# One row per non-admin account and horizon (7 and 30 days). state is measured
# when the horizon is over and recording covered it from the sign-up day on,
# too_new when it is not over, and outside when recording began after the
# sign-up or has no day at or after the horizon's end. Continues a WITH list
# that has days, bounds and accounts.
returns_cte() {
  cat <<'SQL'
, first_returns AS (
  SELECT a.id, a.created, min(d.day) - a.created AS returned_after
  FROM accounts a
  LEFT JOIN days d ON d.user_id = a.id AND d.day > a.created AND d.day < :'read_date'::date
  GROUP BY a.id, a.created
),
returns AS (
  SELECT f.id, f.created, h.n AS horizon,
         coalesce(f.returned_after <= h.n, false) AS returned,
         CASE WHEN b.first_day IS NULL OR f.created < b.first_day THEN 'outside'
              WHEN f.created + h.n >= :'read_date'::date THEN 'too_new'
              WHEN f.created + h.n > b.last_day THEN 'outside'
              ELSE 'measured' END AS state
  FROM first_returns f
  CROSS JOIN bounds b
  CROSS JOIN unnest(ARRAY[7, 30]) AS h(n)
)
SQL
}

# Every query is a single SELECT, or a WITH list of SELECTs and one SELECT over
# it. Admin accounts (users.is_admin) are excluded everywhere but the all_rows
# and admin columns of totals, admin_marks, the first and last recorded day,
# and signup_steps and visitor_actions, whose tables hold no account to test (the
# server leaves admins out of visitor actions as it counts). No personal column
# (email, username, names, location, free text) is in any select list; email is
# read only inside the count of plus-addressed accounts.
section_sql() {
  case "$1" in
    totals)
      cat <<'SQL'
SELECT count(*) AS all_rows,
       count(*) FILTER (WHERE is_admin) AS admin,
       count(*) FILTER (WHERE NOT is_admin) AS non_admin,
       count(*) FILTER (WHERE NOT is_admin AND deleted_at IS NULL) AS non_admin_not_deleted,
       count(*) FILTER (WHERE NOT is_admin AND email_verified) AS non_admin_verified,
       count(*) FILTER (WHERE NOT is_admin AND email LIKE '%+%') AS non_admin_plus_address
FROM users
SQL
      ;;
    created_per_month)
      cat <<'SQL'
SELECT to_char(date_trunc('month', created_at), 'YYYY-MM') AS month,
       count(*) AS created,
       count(*) FILTER (WHERE email_verified) AS verified,
       count(*) FILTER (WHERE deleted_at IS NOT NULL) AS deleted
FROM users
WHERE NOT is_admin
GROUP BY 1
ORDER BY 1
SQL
      ;;
    recent_accounts)
      cat <<'SQL'
SELECT u.id,
       u.created_at::date AS created,
       CASE WHEN u.email_verified THEN 'yes' ELSE 'no' END AS verified,
       CASE WHEN u.is_active THEN 'yes' ELSE 'no' END AS active,
       CASE WHEN u.deleted_at IS NOT NULL THEN 'yes' ELSE 'no' END AS deleted,
       count(b.id) FILTER (WHERE b.action = 'save' AND b.entity_type = 'show') AS show_saves,
       count(b.id) FILTER (WHERE b.action = 'follow') AS follows,
       count(b.id) FILTER (WHERE NOT ((b.action = 'save' AND b.entity_type = 'show') OR b.action = 'follow')) AS other_marks,
       count(DISTINCT b.created_at::date) AS days_with_a_mark,
       min(b.created_at)::date AS first_mark,
       max(b.created_at)::date AS last_mark
FROM (SELECT id, created_at, email_verified, is_active, deleted_at
      FROM users
      WHERE NOT is_admin
      ORDER BY created_at DESC, id DESC
      LIMIT 50) u
LEFT JOIN user_bookmarks b ON b.user_id = u.id
GROUP BY u.id, u.created_at, u.email_verified, u.is_active, u.deleted_at
ORDER BY u.created_at DESC, u.id DESC
SQL
      ;;
    marks_per_month)
      cat <<'SQL'
SELECT to_char(date_trunc('month', b.created_at), 'YYYY-MM') AS month,
       b.action,
       b.entity_type,
       count(*) AS marks,
       count(DISTINCT b.user_id) AS accounts
FROM user_bookmarks b
JOIN users u ON u.id = b.user_id
WHERE NOT u.is_admin
GROUP BY 1, 2, 3
ORDER BY 1, 2, 3
SQL
      ;;
    active_per_month)
      cat <<'SQL'
SELECT to_char(date_trunc('month', b.created_at), 'YYYY-MM') AS month,
       count(DISTINCT b.user_id) AS accounts_with_a_mark,
       count(*) AS marks
FROM user_bookmarks b
JOIN users u ON u.id = b.user_id
WHERE NOT u.is_admin
GROUP BY 1
ORDER BY 1
SQL
      ;;
    admin_marks)
      cat <<'SQL'
SELECT b.action,
       count(*) AS marks,
       max(b.created_at)::date AS last_mark
FROM user_bookmarks b
JOIN users u ON u.id = b.user_id
WHERE u.is_admin
GROUP BY 1
ORDER BY 1
SQL
      ;;
    recording)
      cat <<'SQL'
SELECT 'active days' AS record,
       CASE WHEN count(*) > 0 THEN 'recorded'
            WHEN :'has_active_days'::boolean THEN 'not recorded yet (no rows)'
            ELSE 'not recorded yet (no table)' END AS state,
       coalesce(min(day)::text, 'not_recorded') AS first_day,
       coalesce(max(day)::text, 'not_recorded') AS last_day
FROM (:day_rows) d
UNION ALL
SELECT 'sign-up steps',
       CASE WHEN count(*) > 0 THEN 'recorded'
            WHEN :'has_step_counts'::boolean THEN 'not recorded yet (no rows)'
            ELSE 'not recorded yet (no table)' END,
       coalesce(min(day)::text, 'not_recorded'),
       coalesce(max(day)::text, 'not_recorded')
FROM (:step_rows) s
UNION ALL
SELECT 'visitor actions',
       CASE WHEN count(*) > 0 THEN 'recorded'
            WHEN :'has_action_counts'::boolean THEN 'not recorded yet (no rows)'
            ELSE 'not recorded yet (no table)' END,
       coalesce(min(day)::text, 'not_recorded'),
       coalesce(max(day)::text, 'not_recorded')
FROM (:action_rows) v
SQL
      ;;
    weekly)
      activity_ctes "$(complete_weeks_sql)"
      returns_cte
      cat <<'SQL'
, cohorts AS (
  SELECT c.week_start, h.n AS horizon,
         count(r.id) AS accounts,
         count(r.id) FILTER (WHERE r.state = 'measured') AS measured,
         count(r.id) FILTER (WHERE r.state = 'measured' AND r.returned) AS returned,
         CASE WHEN count(r.id) FILTER (WHERE r.state = 'measured') > 0 THEN NULL
              WHEN count(r.id) FILTER (WHERE r.state = 'too_new') > 0 THEN 'too_new'
              WHEN count(r.id) > 0 OR c.first_day IS NULL OR c.period_end < c.first_day THEN 'not_recorded'
              WHEN c.period_end + h.n >= :'read_date'::date THEN 'too_new'
              WHEN c.period_end + h.n > c.last_day THEN 'not_recorded' END AS missing
  FROM coverage c
  CROSS JOIN unnest(ARRAY[7, 30]) AS h(n)
  LEFT JOIN returns r ON r.horizon = h.n AND r.created BETWEEN c.week_start AND c.period_end
  GROUP BY c.week_start, c.period_end, c.first_day, c.last_day, h.n
)
SELECT c.week_start,
       w.accounts AS sign_ups,
       CASE WHEN c.week_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(DISTINCT a.user_id) FROM account_days a
                  WHERE a.day BETWEEN c.week_start AND c.period_end)::text END AS weekly_active,
       CASE WHEN c.window_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(*) FROM flags f WHERE f.week_start = c.week_start)::text END AS active_28d,
       CASE WHEN c.window_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(*) FROM flags f WHERE f.week_start = c.week_start
                    AND (f.marked OR f.calendar))::text END AS engaged_28d_at_least,
       CASE WHEN c.window_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(*) FROM flags f WHERE f.week_start = c.week_start
                    AND NOT (f.marked OR f.calendar) AND f.calendar_unplaced)::text END AS engaged_28d_unknown,
       coalesce(w.missing, w.measured::text) AS measured_7d,
       coalesce(w.missing, w.returned::text) AS returned_7d,
       coalesce(m.missing, m.measured::text) AS measured_30d,
       coalesce(m.missing, m.returned::text) AS returned_30d,
       c.week_days,
       c.window_days
FROM coverage c
JOIN cohorts w ON w.week_start = c.week_start AND w.horizon = 7
JOIN cohorts m ON m.week_start = c.week_start AND m.horizon = 30
ORDER BY c.week_start
SQL
      ;;
    activity_now)
      activity_ctes "SELECT :'read_date'::date - 6 AS week_start, :'read_date'::date AS period_end"
      cat <<'SQL'
SELECT c.window_start,
       c.week_days AS last_7_days_coverage,
       c.window_days AS window_coverage,
       CASE WHEN c.week_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(DISTINCT a.user_id) FROM account_days a
                  WHERE a.day BETWEEN c.week_start AND c.period_end)::text END AS visited_last_7_days,
       CASE WHEN c.window_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(*) FROM flags)::text END AS active_28d,
       CASE WHEN c.window_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(*) FROM flags WHERE marked OR calendar)::text END AS engaged_28d,
       CASE WHEN c.window_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(*) FROM flags WHERE marked)::text END AS engaged_with_a_mark,
       CASE WHEN c.window_days = 'none' THEN 'not_recorded'
            ELSE (SELECT count(*) FROM flags WHERE calendar AND NOT marked)::text END AS engaged_by_calendar_only
FROM coverage c
SQL
      ;;
    returned)
      cat <<'SQL'
WITH days AS (:day_rows),
bounds AS (SELECT min(day) AS first_day, max(day) AS last_day FROM days),
accounts AS (SELECT id, created_at::date AS created FROM users WHERE NOT is_admin)
SQL
      returns_cte
      cat <<'SQL'
, tallies AS (
  SELECT h.n AS horizon,
         count(r.id) AS accounts,
         count(r.id) FILTER (WHERE r.state = 'outside') AS outside_recording,
         count(r.id) FILTER (WHERE r.state = 'too_new') AS too_new,
         count(r.id) FILTER (WHERE r.state = 'measured') AS measured,
         count(r.id) FILTER (WHERE r.state = 'measured' AND r.returned) AS returned
  FROM unnest(ARRAY[7, 30]) AS h(n)
  LEFT JOIN returns r ON r.horizon = h.n
  GROUP BY h.n
)
SELECT t.horizon AS within_days,
       t.accounts,
       t.outside_recording,
       t.too_new,
       CASE WHEN b.first_day IS NULL THEN 'not_recorded' ELSE t.measured::text END AS measured,
       CASE WHEN b.first_day IS NULL THEN 'not_recorded'
            WHEN t.measured = 0 THEN 'none measured'
            ELSE t.returned::text END AS returned,
       CASE WHEN b.first_day IS NULL THEN 'not_recorded'
            WHEN t.measured = 0 THEN 'none measured'
            ELSE round(t.returned / (t.measured / 100.0), 1)::text END AS returned_percent
FROM tallies t
CROSS JOIN bounds b
ORDER BY t.horizon
SQL
      ;;
    calendar_links)
      cat <<'SQL'
SELECT coalesce(r.client, 'any client') AS client,
       count(DISTINCT r.token_id) FILTER (WHERE r.last_read_at >= :'read_date'::date - 6) AS links_read_last_7_days,
       count(DISTINCT r.token_id) FILTER (WHERE r.last_read_at >= :'read_date'::date - (:window_days - 1)) AS links_read_last_28_days
FROM calendar_feed_reads r
JOIN calendar_tokens t ON t.id = r.token_id
JOIN users u ON u.id = t.user_id
WHERE NOT u.is_admin AND r.last_read_at < :'read_date'::date + 1
GROUP BY GROUPING SETS ((r.client), ())
ORDER BY grouping(r.client), 1
SQL
      ;;
    # The three types here write one row per channel, and their email row is not
    # in the bell. An email_only row is never in the bell. Every other row is.
    # The list must match emailLaneAlertTypes in
    # backend/internal/services/notification; the self-test compares them.
    notifications)
      cat <<'SQL'
SELECT coalesce(n.entity_type, 'all types') AS type,
       count(*) AS sent,
       count(n.read_at) AS marked_read,
       count(DISTINCT n.user_id) AS accounts_sent,
       count(DISTINCT n.user_id) FILTER (WHERE n.read_at IS NOT NULL) AS accounts_marking_read
FROM notification_log n
JOIN users u ON u.id = n.user_id
WHERE NOT u.is_admin
  AND NOT (n.channel = 'email'
           AND n.entity_type IN ('artist_show_alert', 'venue_show_alert', 'artist_release_digest'))
  AND n.channel <> 'email_only'
  AND n.sent_at >= :'read_date'::date - (:window_days - 1) AND n.sent_at < :'read_date'::date + 1
GROUP BY GROUPING SETS ((n.entity_type), ())
ORDER BY grouping(n.entity_type), 1
SQL
      ;;
    # A step or source is printed only when it is shaped like a fixed name, so
    # a path or an address stored there by mistake never reaches the doc.
    signup_steps)
      cat <<'SQL'
WITH steps AS (:step_rows),
bounds AS (SELECT min(day) AS first_day, max(day) AS last_day FROM steps),
named AS (
  SELECT date_trunc('week', day)::date AS week_start,
         CASE WHEN step ~ '^[a-z_]{1,32}$' THEN step ELSE '(unexpected value)' END AS step,
         CASE WHEN source ~ '^[a-z_]{1,32}$' THEN source ELSE '(unexpected value)' END AS source,
         count
  FROM steps
  WHERE day >= date_trunc('week', :'read_date'::date) - :weeks * interval '1 week'
    AND day < date_trunc('week', :'read_date'::date)
)
SELECT n.week_start, n.step, n.source, sum(n.count) AS total,
       CASE WHEN b.first_day > n.week_start OR b.last_day < least(n.week_start + 6, :'read_date'::date - 1)
            THEN 'partial' ELSE 'full' END AS week_days
FROM named n
CROSS JOIN bounds b
GROUP BY n.week_start, n.step, n.source, b.first_day, b.last_day
ORDER BY n.week_start, array_position(ARRAY['started', 'created', 'verified', 'first_mark'], n.step), n.step, n.source
SQL
      ;;
    # One row per week, recorded or not. A week without a single action is taken
    # as not recorded, and the week holding the first recorded day as partial,
    # because recording can begin in the middle of a day.
    visitor_actions)
      printf 'WITH actions AS (:action_rows),\nbounds AS (SELECT min(day) AS first_day, max(day) AS last_day FROM actions),\n'
      printf 'periods AS (%s)\n' "$(complete_weeks_sql)"
      printf 'SELECT s.week_start,\n'
      local pair total
      for pair in "${ACTION_COLUMNS[@]}"; do
        total="coalesce(sum(a.count) FILTER (WHERE a.action = '${pair%%:*}'"
        printf "       CASE WHEN count(a.day) = 0 THEN 'not_recorded' ELSE %s), 0)::text END AS %s,\n" "$total" "${pair#*:}"
        printf "       CASE WHEN count(a.day) = 0 THEN 'not_recorded' ELSE %s AND a.signed_in), 0)::text END AS %s_signed_in,\n" "$total" "${pair#*:}"
      done
      cat <<'SQL'
       CASE WHEN count(a.day) = 0 THEN 'none'
            WHEN b.first_day >= s.week_start OR b.last_day < s.period_end THEN 'partial'
            ELSE 'full' END AS week_days
FROM periods s
CROSS JOIN bounds b
LEFT JOIN actions a ON a.day BETWEEN s.week_start AND s.period_end
GROUP BY s.week_start, s.period_end, b.first_day, b.last_day
ORDER BY s.week_start
SQL
      ;;
    *) die "internal: no query for section $1" ;;
  esac
}

# psql writes each result to its own file (\o, a client-side meta-command) as
# tab-separated text with a header row. Relative names keep the paths free of
# anything psql would need quoted, so psql runs inside $WORK.
feed="$(prelude_sql)"$'\n'
for section in "${SECTIONS[@]}"; do
  feed+="\\o ${section}.tsv"$'\n'"$(section_sql "$section");"$'\n'
done

# psql's messages can name the user (a failed password check does); they are
# shown with the user and password replaced.
REDACT='
import os, sys
text = sys.stdin.read()
for name in ("PGPASSWORD", "PGUSER"):
    value = os.environ.get(name, "")
    if value:
        text = text.replace(value, "<redacted>")
sys.stdout.write(text)
'

note "reading (read-only, ${CONNECT_TIMEOUT_SECONDS}s connect timeout, $STATEMENT_TIMEOUT per statement)"
# The connection settings are exported only in this subshell, so psql is the
# one process that receives the credential.
psql_status=0
(
  cd "$WORK"
  export PGHOST="$CONN_PGHOST" PGPORT="$CONN_PGPORT" PGUSER="$CONN_PGUSER" PGDATABASE="$CONN_PGDATABASE"
  if [ -n "$CONN_PGPASSWORD" ]; then export PGPASSWORD="$CONN_PGPASSWORD"; fi
  export PGOPTIONS="$SESSION_OPTIONS" PGCONNECT_TIMEOUT="$CONNECT_TIMEOUT_SECONDS" PGAPPNAME="accounts-snapshot"
  printf '%s' "$feed" | psql -X -q -A -F $'\t' -P footer=off -v ON_ERROR_STOP=1 --single-transaction -f -
) >"$WORK/psql.log" 2>&1 || psql_status=$?
if [ "$psql_status" -ne 0 ]; then
  note "psql failed (exit $psql_status); nothing was written. Its output, with the user and password redacted:"
  PGUSER="$CONN_PGUSER" PGPASSWORD="$CONN_PGPASSWORD" python3 -I -c "$REDACT" <"$WORK/psql.log" >&2 \
    || note "(could not redact psql's output, so it is not shown)"
  exit 1
fi
for section in "${SECTIONS[@]}"; do
  [ -s "$WORK/$section.tsv" ] || die "psql exited 0 but wrote no $section result; nothing was written"
done

# --- Render ----------------------------------------------------------------------

# Markdown table from psql's tab-separated output (header row first). A column
# whose every value is an integer is right-aligned.
render_table() {
  awk -F '\t' '
    function esc(s) { gsub(/\|/, "\\|", s); return s }
    { rows = NR; if (NF > cols) cols = NF; for (i = 1; i <= NF; i++) cell[NR, i] = $i }
    END {
      line = "|"; rule = "|"
      for (i = 1; i <= cols; i++) {
        numeric = (rows > 1)
        for (r = 2; r <= rows; r++) if (cell[r, i] !~ /^-?[0-9]+$/) numeric = 0
        line = line " " esc(cell[1, i]) " |"
        rule = rule (numeric ? " ---: |" : " --- |")
      }
      print line; print rule
      for (r = 2; r <= rows; r++) {
        line = "|"
        for (i = 1; i <= cols; i++) line = line " " esc(cell[r, i]) " |"
        print line
      }
      if (rows == 1) { print ""; print "_No rows._" }
    }
  ' "$WORK/$1.tsv"
}

# cell <section> <row> <column name>: one value of a result, rows counted from 1
# below the header.
cell() {
  awk -F '\t' -v row="$2" -v name="$3" '
    NR == 1 { for (i = 1; i <= NF; i++) if ($i == name) c = i }
    NR == row + 1 && c { print $c }
  ' "$WORK/$1.tsv"
}

non_admin="$(cell totals 1 non_admin)"
[[ "$non_admin" =~ ^[0-9]+$ ]] || die "the totals result has no non_admin count; nothing was written"
if [ "$TOTALS_ONLY" -eq 0 ]; then
  listed="$(awk 'END { print NR - 1 }' "$WORK/recent_accounts.tsv")"
  not_listed=$((non_admin - listed))
  # One repeatable-read transaction makes this impossible; a negative count means
  # the queries no longer describe the same accounts.
  [ "$not_listed" -ge 0 ] || die "more accounts listed than counted; the queries disagree, so nothing was written"
fi
days_state="$(cell recording 1 state)"
days_first="$(cell recording 1 first_day)"
days_last="$(cell recording 1 last_day)"
steps_state="$(cell recording 2 state)"
steps_first="$(cell recording 2 first_day)"
steps_last="$(cell recording 2 last_day)"
actions_state="$(cell recording 3 state)"
actions_first="$(cell recording 3 first_day)"
actions_last="$(cell recording 3 last_day)"
window_coverage="$(cell activity_now 1 window_coverage)"
for value in "$days_state" "$days_first" "$days_last" "$steps_state" "$steps_first" "$steps_last" \
  "$actions_state" "$actions_first" "$actions_last" "$window_coverage"; do
  [ -n "$value" ] || die "a result lacks a recording state; nothing was written"
done

write_activity() {
  printf '\n## 7. What is recorded, and since when\n\n'
  printf 'An active day is a UTC day on which a signed-in account opened the site or the app. Nothing before the first day can be recovered, and the first day may itself be partial. Recording is taken to run from the first day to the last day any account has: a period past the last day is partial or `not_recorded`, but a gap between them cannot be seen here. Purging an account removes its days, so the first day can move later. Sign-up steps and visitor actions are daily totals.\n\n'
  render_table recording

  printf '\n## 8. Weekly sign-ups and activity\n\n'
  printf 'The %s most recent complete Monday-to-Sunday weeks (UTC); the current week is left out.\n\n' "$WEEKS"
  printf -- '- `sign_ups`: accounts created that week that still exist.\n'
  printf -- '- `weekly_active`: accounts with at least one active day that week.\n'
  printf -- '- `active_28d`: accounts active on at least %s different days in the %s days ending that Sunday.\n' "$ACTIVE_DAYS" "$WINDOW_DAYS"
  printf -- '- `engaged_28d_at_least`: of those, accounts that also saved or followed something that still stands, or whose calendar link has a stored read, inside the same %s days.\n' "$WINDOW_DAYS"
  printf -- '- `engaged_28d_unknown`: further active accounts whose calendar link was read by that Sunday and again after it. Only the first and last read are stored, and neither is inside the window, so whether another read was is unknown. They are not in `engaged_28d_at_least`. This is not a weekly history of calendar use.\n'
  printf -- '- `measured_7d`, `returned_7d`, `measured_30d`, `returned_30d`: by week of sign-up, the accounts old enough to measure and those that returned (table 10 has the rule). `too_new` means that week has nothing to measure until its 7 or 30 days are over.\n'
  printf -- '- `week_days`, `window_days`: whether recording covered the week and the %s days. `partial` means recording began or ended inside them, so the figure is too low to compare with a `full` one.\n\n' "$WINDOW_DAYS"
  printf '%s\n\n' "$WEEKLY_MARKER"
  render_table weekly

  printf '\n## 9. Active and engaged accounts at this read\n\n'
  printf 'The %s UTC days ending on the read date, which is itself unfinished. Active is %s or more different active days. Engaged is active, and also a save or follow made in the window that still stands, or a calendar link last read in it.\n\n' "$WINDOW_DAYS" "$ACTIVE_DAYS"
  printf '**A calendar read can be the calendar app refreshing by itself**, with nobody looking. `engaged_by_calendar_only` is how many engaged accounts rest on that alone.\n\n'
  case "$window_coverage" in
    full) ;;
    partial) printf '**Partial window:** recording covers only part of the %s days (first recorded day %s, last %s), so active and engaged are too low.\n\n' "$WINDOW_DAYS" "$days_first" "$days_last" ;;
    *) printf '`visited_last_7_days` has its own coverage column.\n\n**Active and engaged are not_recorded, not zero:** this window holds fewer than %s recorded days, so no account could count (active days: %s).\n\n' "$ACTIVE_DAYS" "$days_state" ;;
  esac
  render_table activity_now

  printf '\n## 10. Accounts that returned after sign-up\n\n'
  printf 'Returned means an active day on a later UTC date than the sign-up, within 7 or 30 days of it. `measured` holds only accounts whose 7 or 30 days are over and were recorded from sign-up to the end. `outside_recording` (recording began after the sign-up, or its last day is before the end) and `too_new` count the accounts left out. An evening visit in the United States that runs past midnight UTC counts as a second day. Purged accounts are gone from both sides, which can raise the share.\n\n'
  if [ "$days_state" != recorded ]; then printf '**Active days: %s.**\n\n' "$days_state"; fi
  render_table returned

  printf '\n## 11. Calendar links read, by client\n\n'
  printf 'Links whose last recorded read is in the last 7 or %s UTC days, the read date included. One link read by two clients is in both rows and once in `any client`. A read can be the calendar app refreshing by itself, so this counts live subscriptions, not people looking. `other` is every client that is not recognised, which can include tools that are not calendars. A replaced or revoked link takes its reads with it. Only the first and last read are kept, so this cannot show how often a link is read.\n\n' "$WINDOW_DAYS"
  render_table calendar_links

  printf '\n## 12. In-app notifications, last %s days\n\n' "$WINDOW_DAYS"
  printf 'Notifications written to the site'"'"'s notification list in the last %s UTC days, by type; rows that stand only for an email are left out. `marked_read` is the nearest stored signal to opened: it is set by clicking the notification, by marking it read, or by marking all read at once. So it can count notifications nobody opened, and it misses ones seen in the list but not clicked, and ones opened from an email. A notification whose show is no longer visible still counts as sent.\n\n' "$WINDOW_DAYS"
  render_table notifications

  printf '\n## 13. Sign-up steps by week and source\n\n'
  if [ "$steps_state" != recorded ]; then
    printf 'Sign-up steps: %s.\n' "$steps_state"
  elif [ "$(awk 'END { print NR }' "$WORK/signup_steps.tsv")" -eq 1 ]; then
    printf 'Recorded since %s, but no complete week in the last %s has a recorded step. That is not a zero for a week before recording began.\n' "$steps_first" "$WEEKS"
  else
    printf 'Complete weeks only. The first recorded day is %s and the last is %s: weeks outside them are not recorded, not zero, and a week that is only partly inside them is `partial`. Between them, a step or source with no row was not counted that week. Steps are daily totals with no account attached, so they cannot follow one person from step to step, and admin accounts cannot be taken out here.\n\n' "$steps_first" "$steps_last"
    render_table signup_steps
  fi

  printf '\n## 14. Visitor actions by week\n\n'
  printf 'What visitors did on the site, signed in or not, in the same complete weeks as table 8. Each `_signed_in` column is the part of the total beside it that came from signed-in visitors.\n\n'
  printf -- '- `ticket_links_clicked`: ticket links clicked. A ticket link is shown only when an affiliate partner is set up for its seller or the show is free, so few are shown without a partner.\n'
  printf -- '- `list_players_opened`: music players opened from a show in a list. Pages that draw their players already open count nothing, and pressing play is never seen.\n'
  printf -- '- `pages_shared`: a share completed, or the page link copied.\n'
  printf -- '- `calendar_adds`: a calendar app opened, or a calendar file downloaded. Whether the visitor finished is not known.\n'
  printf -- '- `listen_links_clicked`: links to Bandcamp or Spotify clicked.\n'
  printf -- '- `week_days`: `partial` is the week recording began in, or a week after whose last recorded day no action has been recorded, so its totals can be too low; `none` is a week in which no action was recorded at all.\n\n'
  printf 'These are totals of actions, not of people. Signed-out totals can include scripts. Actions by signed-in admin accounts are not counted.\n\n'
  if [ "$actions_state" = recorded ]; then
    printf 'The first recorded day is %s and the last is %s.\n\n' "$actions_first" "$actions_last"
  else
    printf '**Visitor actions: %s.**\n\n' "$actions_state"
  fi
  printf '%s\n\n' "$ACTIONS_MARKER"
  render_table visitor_actions
}

# Called as a plain statement, not inside a condition, so errexit applies to
# every line: a table that fails to render stops the run before publishing.
write_doc() {
  printf '# Accounts snapshot %s\n\n' "$READ_DATE"
  printf -- '- Read at: %s (UTC)\n' "$READ_AT"
  printf -- '- Target: %s\n' "$TARGET_LABEL"
  printf -- '- Script: `scripts/accounts-snapshot.sh` (%s)\n' "$script_version"
  printf -- '- All reads ran in one read-only, repeatable-read transaction, so they agree with each other.\n'
  if [ "$TOTALS_ONLY" -eq 1 ]; then
    printf -- '- Totals only: the table with a row per account was not read.\n'
  fi
  printf -- '- Admin accounts (`users.is_admin`) are left out of every table except the `all_rows` and `admin` columns of the totals, table 6, the first and last recorded days in table 7, and the sign-up steps, which are stored without an account. Visitor actions are stored without one too, and admin actions are never counted there.\n'
  printf -- '- A mark is a `user_bookmarks` row (a save, follow or bookmark). Dates and months are UTC. Months with no rows are omitted.\n'
  printf -- '- No personal value is selected.\n'
  printf -- '- `not_recorded` means nothing was being recorded, or no day was recorded for any account. It is never a zero.\n'
  printf -- '- **Every count is of rows that exist at the read.** A deleted account is kept through the account-recovery window, then purged with its marks, and an unsaved or unfollowed mark is removed. So a past month can shrink between reads: compare past months as survivors, and read change from the newest months.\n\n'

  printf '## 1. Totals\n\n'
  printf 'Non-admin columns count deleted accounts still in the recovery window, except `non_admin_not_deleted`. `non_admin_plus_address` counts addresses holding a `+`; those accounts are in every other table too.\n\n'
  render_table totals
  printf '\n## 2. Non-admin accounts created per month\n\n'
  printf 'Created counts the accounts of that month that still exist. Verified and deleted are their current state; deleted means deleted and not yet purged.\n\n'
  render_table created_per_month
  if [ "$TOTALS_ONLY" -eq 1 ]; then
    printf '\n## 3. The most recently created non-admin accounts\n\nLeft out: this is a totals-only read.\n'
  else
    printf '\n## 3. The %s most recently created non-admin accounts\n\n' "$listed"
    printf 'Active is `users.is_active`, the account-state flag (false once the account is deleted), not engagement. Show saves are `save` marks on shows; other marks are every mark that is neither a show save nor a follow.\n\n'
    render_table recent_accounts
    printf '\n%s non-admin account(s) are not listed.\n' "$not_listed"
  fi
  printf '\n## 4. Non-admin marks per month, by action and entity type\n\n'
  render_table marks_per_month
  printf '\n## 5. Non-admin accounts with any mark, per month\n\n'
  render_table active_per_month
  printf '\n## 6. Admin accounts'"'"' marks by action (scale only)\n\n'
  printf 'Admin activity is not user growth. It is here only to show how much of the raw table admin accounts make up.\n\n'
  render_table admin_marks
  write_activity
}

STAGE="$(mktemp "$OUT_DIR/.accounts-snapshot.XXXXXX")" || die "could not write to $OUT_DIR"
write_doc >"$STAGE"

# Publish by hard link: ln refuses an existing destination, so a doc that
# appeared during the run is never replaced, and the doc appears whole or not
# at all.
ln "$STAGE" "$DOC_PATH" 2>"$WORK/ln.err" \
  || die "could not create $DOC_PATH ($(<"$WORK/ln.err")); if it appeared during the run, it was not overwritten"

note "wrote $DOC_PATH"
printf '%s\n' "$DOC_PATH"
