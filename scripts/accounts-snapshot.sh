#!/usr/bin/env bash
#
# accounts-snapshot.sh: a read-only snapshot of accounts and their marks,
# written as a dated record for the growth read.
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
#   scripts/accounts-snapshot.sh --production [--out DIR]
#   scripts/accounts-snapshot.sh --database-url-env NAME [--out DIR]
#
#   --production            Read production's Postgres. The URL comes from
#                           `railway variables --json -s Postgres -e production`
#                           (key DATABASE_PUBLIC_URL), so run it from a directory
#                           linked to the Railway project. Railway must report
#                           the production environment; the project it reports
#                           is printed and written to the doc. The session is
#                           always encrypted: sslmode require by default, and
#                           the stronger of the URL's sslmode and the caller's
#                           PGSSLMODE applies (verify-ca, verify-full). A production
#                           read happens only on the owner's word, in the
#                           session that holds it; dispatched agents never
#                           pass this.
#   --database-url-env NAME Read the database whose postgres:// URL is in the
#                           environment variable NAME (only the name is given,
#                           so the URL never reaches argv).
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
#     every query is a SELECT, run in one read-only repeatable-read transaction
#     so the tables agree with each other.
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
SECTIONS=(totals created_per_month recent_accounts marks_per_month active_per_month admin_marks)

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
A read-only snapshot of accounts and their marks, written as a dated record.

Usage:
  scripts/accounts-snapshot.sh --production [--out DIR]
  scripts/accounts-snapshot.sh --database-url-env NAME [--out DIR]

  --production            Read production's Postgres through the Railway CLI.
                          Only on the owner's word; never from a dispatched agent.
  --database-url-env NAME Read the database whose postgres:// URL is in the
                          environment variable NAME.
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
URL_ENV_NAME=""
OUT_DIR=""
while [ $# -gt 0 ]; do
  case "$1" in
    --production)
      PRODUCTION=1
      shift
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
DOC_NAME="accounts-snapshot-${READ_DATE}.md"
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

# Every query is a single SELECT. Admin accounts (users.is_admin) are excluded
# everywhere but the all_rows and admin columns of totals and admin_marks. No personal column (email, username, names,
# location, free text) is in any select list; email is read only inside the
# count of plus-addressed accounts.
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
    *) die "internal: no query for section $1" ;;
  esac
}

# psql writes each result to its own file (\o, a client-side meta-command) as
# tab-separated text with a header row. Relative names keep the paths free of
# anything psql would need quoted, so psql runs inside $WORK.
feed=""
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

non_admin="$(awk -F '\t' 'NR == 1 { for (i = 1; i <= NF; i++) if ($i == "non_admin") c = i } NR == 2 && c { print $c }' "$WORK/totals.tsv")"
listed="$(awk 'END { print NR - 1 }' "$WORK/recent_accounts.tsv")"
[[ "$non_admin" =~ ^[0-9]+$ ]] || die "the totals result has no non_admin count; nothing was written"
not_listed=$((non_admin - listed))
# One repeatable-read transaction makes this impossible; a negative count means
# the queries no longer describe the same accounts.
[ "$not_listed" -ge 0 ] || die "more accounts listed than counted; the queries disagree, so nothing was written"

# Called as a plain statement, not inside a condition, so errexit applies to
# every line: a table that fails to render stops the run before publishing.
write_doc() {
  printf '# Accounts snapshot %s\n\n' "$READ_DATE"
  printf -- '- Read at: %s (UTC)\n' "$READ_AT"
  printf -- '- Target: %s\n' "$TARGET_LABEL"
  printf -- '- Script: `scripts/accounts-snapshot.sh` (%s)\n' "$script_version"
  printf -- '- All reads ran in one read-only, repeatable-read transaction, so they agree with each other.\n'
  printf -- '- Admin accounts (`users.is_admin`) are left out of every table except the `all_rows` and `admin` columns of the totals and the last table.\n'
  printf -- '- A mark is a `user_bookmarks` row (a save, follow or bookmark). Dates and months are UTC. Months with no rows are omitted.\n'
  printf -- '- No personal value is selected.\n'
  printf -- '- **Every count is of rows that exist at the read.** A deleted account is kept through the account-recovery window, then purged with its marks, and an unsaved or unfollowed mark is removed. So a past month can shrink between reads: compare past months as survivors, and read change from the newest months.\n\n'

  printf '## 1. Totals\n\n'
  printf 'Non-admin columns count deleted accounts still in the recovery window, except `non_admin_not_deleted`. `non_admin_plus_address` counts addresses holding a `+`; those accounts are in every other table too.\n\n'
  render_table totals
  printf '\n## 2. Non-admin accounts created per month\n\n'
  printf 'Created counts the accounts of that month that still exist. Verified and deleted are their current state; deleted means deleted and not yet purged.\n\n'
  render_table created_per_month
  printf '\n## 3. The %s most recently created non-admin accounts\n\n' "$listed"
  printf 'Active is `users.is_active`, the account-state flag (false once the account is deleted), not engagement. Show saves are `save` marks on shows; other marks are every mark that is neither a show save nor a follow.\n\n'
  render_table recent_accounts
  printf '\n%s non-admin account(s) are not listed.\n' "$not_listed"
  printf '\n## 4. Non-admin marks per month, by action and entity type\n\n'
  render_table marks_per_month
  printf '\n## 5. Non-admin accounts with any mark, per month\n\n'
  render_table active_per_month
  printf '\n## 6. Admin accounts'"'"' marks by action (scale only)\n\n'
  printf 'Admin activity is not user growth. It is here only to show how much of the raw table admin accounts make up.\n\n'
  render_table admin_marks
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
