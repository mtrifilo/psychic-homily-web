#!/usr/bin/env bash
# scripts/accounts-snapshot_test.sh
#
# Self-test for scripts/accounts-snapshot.sh, against stub railway, psql and
# date first on PATH. The stubs log their argv (and psql its PG* environment
# and the SQL it was fed), and psql answers each \o section with a fixture TSV.
# Asserts: the refusals (no target, both targets, a value where a NAME belongs,
# an unset or empty variable, malformed or non-UTF-8 URLs, a missing binary, an
# existing doc or a symlink in its place, the default output directory in a
# linked worktree); that --production asks Railway for exactly the production
# environment and the Postgres service, refuses another environment, records
# the project, and with --expect-project refuses another one before psql runs; that the URL, user and password (percent-encoded and
# decoded) reach no argv, no stdout, no stderr, no stub log and no doc, also
# under bash -x, -v and -xv and when psql fails, and the host reaches no argv,
# and the credential reaches no process but psql (awk and git are logged), also
# under bash -a; that the read-only option, the statement timeout, the connect
# timeout and the TSV flags reach psql, and of a caller's PG* settings only the
# TLS ones do; the sslmode precedence, and that a production read below sslmode
# require is refused; that a psql failure or a table that fails to render
# leaves no doc, a URL as --out is refused, and a doc that appears during the
# read is not replaced; the rendered doc; the default output directory; and
# that the SQL fed to psql is SELECT statements only, names only allowlisted
# identifiers, and filters admin accounts as each section requires.
#
# A second part runs the real psql against a throwaway Postgres, because a stub
# cannot show what the SQL answers: with user_active_days, signup_step_counts and
# visitor_action_counts absent, empty, filled and only partly covering a window, that unrecorded
# figures are never zero, admin accounts are left out, the windows' edges hold,
# and a totals-only doc holds no account id. The server is a temporary one from
# a local initdb, or the one in ACCOUNTS_SNAPSHOT_TEST_DATABASE_URL, a superuser
# URL on 127.0.0.1 without a query string, where it creates and drops its own
# databases. With neither, this part is skipped, except in CI, where that fails.
#
# Runs in CI (Migration Lint) and locally:
#   bash scripts/accounts-snapshot_test.sh
#
# Needs bash, python3 and git. Apart from that server's databases it touches
# nothing outside its own mktemp -d, and it needs no network.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UNDER_TEST="$SCRIPT_DIR/accounts-snapshot.sh"

TMP="$(mktemp -d)" || exit 1
# PG_STOP is set while a server or a database of this test's own is up.
PG_STOP=""
cleanup() {
  if [ -n "$PG_STOP" ]; then "$PG_STOP"; fi
  rm -rf "$TMP"
}
trap cleanup EXIT

REAL_DATE="$(command -v date)" || { echo "date is required"; exit 1; }
REAL_AWK="$(command -v awk)" || { echo "awk is required"; exit 1; }
REAL_GIT="$(command -v git)" || { echo "git is required"; exit 1; }
# libpq settings override parts of a URL (PGHOSTADDR its host), so none of the
# caller's may reach the real psql below.
while IFS= read -r name; do unset -v "$name"; done < <(compgen -e | grep '^PG' || true)
REAL_PSQL="$(command -v psql || true)"
export REAL_DATE REAL_AWK REAL_GIT
FAILURES=0
CASE=""
READ_DATE="2026-11-30"

fail() {
  FAILURES=$((FAILURES + 1))
  echo "FAIL [$CASE]: $*"
}

# --- Invented credentials --------------------------------------------------------

# The encoded forms are what the URL carries; the decoded forms are what psql
# must receive in PGUSER and PGPASSWORD.
USER_ENCODED="snap%40fixture"
USER_DECODED="snap@fixture"
PASSWORD_ENCODED="Zq7%3Avx%2Fw%40k%25e9"
PASSWORD_DECODED="Zq7:vx/w@k%e9"
DB_HOST="db.fixture.invalid"
GOOD_URL="postgres://${USER_ENCODED}:${PASSWORD_ENCODED}@${DB_HOST}:6543/fixture_db?sslmode=disable"
SECRETS=("$GOOD_URL" "$USER_ENCODED" "$USER_DECODED" "$PASSWORD_ENCODED" "$PASSWORD_DECODED" "Zq7")
SECRETS_FILE="$TMP/secrets"
printf '%s\n' "${SECRETS[@]}" >"$SECRETS_FILE"
# What psql must receive in PGOPTIONS: read-only, 20s per statement, UTC, one
# repeatable-read transaction.
EXPECTED_PGOPTIONS='PGOPTIONS=-c default_transaction_read_only=on -c statement_timeout=20s -c TimeZone=UTC -c default_transaction_isolation=repeatable\ read'

# --- Stubs -----------------------------------------------------------------------

STUB_BIN="$TMP/bin"
FIXTURES="$TMP/fixtures"
mkdir -p "$STUB_BIN" "$FIXTURES"

cat >"$STUB_BIN/date" <<'STUB'
#!/usr/bin/env bash
if [ "$*" = "-u +%Y-%m-%dT%H:%M:%SZ" ]; then echo "${STUB_READ_DATE}T10:20:30Z"; exit 0; fi
exec "$REAL_DATE" "$@"
STUB

cat >"$STUB_BIN/railway" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$STUB_LOG_DIR/railway.argv"
if [ -n "${STUB_RAILWAY_FAIL:-}" ]; then echo "stub railway: not logged in" >&2; exit 1; fi
cat "$STUB_RAILWAY_JSON"
STUB

# psql answers each `\o <file>` line of its stdin with the fixture of that
# name, skipping the STUB_PSQL_SKIP section. STUB_PSQL_FAIL makes it write
# its first result, then fail the way a refused password does.
# STUB_PSQL_CREATE names a file it creates, as a concurrent run would.
cat >"$STUB_BIN/psql" <<'STUB'
#!/usr/bin/env bash
if [ -n "${STUB_PSQL_CREATE:-}" ]; then echo "written by another run" >"$STUB_PSQL_CREATE"; fi
printf '%s\n' "$@" >>"$STUB_LOG_DIR/psql.argv"
echo "cwd=$PWD" >>"$STUB_LOG_DIR/psql.argv"
env >"$STUB_LOG_DIR/psql.env"
cat >"$STUB_LOG_DIR/psql.stdin"
while read -r meta file; do
  [ "$meta" = '\o' ] || continue
  [ "$file" = "${STUB_PSQL_SKIP:-}.tsv" ] && continue
  cp "$STUB_FIXTURES/$file" "./$file"
  if [ -n "${STUB_PSQL_FAIL:-}" ]; then
    echo "psql: error: FATAL:  password authentication failed for user \"$PGUSER\" (sent $PGPASSWORD)" >&2
    exit 2
  fi
done <"$STUB_LOG_DIR/psql.stdin"
STUB
# awk and git log the environment they were given (no process but psql may
# hold the credential) and run the real tool. awk fails on the file named by
# STUB_AWK_FAIL, as a render that goes wrong would.
cat >"$STUB_BIN/awk" <<'STUB'
#!/usr/bin/env bash
env >>"$STUB_LOG_DIR/awk.env"
if [ -n "${STUB_AWK_FAIL:-}" ]; then
  case "${*: -1}" in *"/$STUB_AWK_FAIL") echo "stub awk: cannot render" >&2; exit 2 ;; esac
fi
exec "$REAL_AWK" "$@"
STUB
cat >"$STUB_BIN/git" <<'STUB'
#!/usr/bin/env bash
env >>"$STUB_LOG_DIR/git.env"
exec "$REAL_GIT" "$@"
STUB
chmod +x "$STUB_BIN/date" "$STUB_BIN/railway" "$STUB_BIN/psql" "$STUB_BIN/awk" "$STUB_BIN/git"

tsv() { printf '%s\n' "$@" | tr '~' '\t'; }
tsv 'all_rows~admin~non_admin~non_admin_not_deleted~non_admin_verified~non_admin_plus_address' \
  '57~4~53~51~40~3' >"$FIXTURES/totals.tsv"
tsv 'month~created~verified~deleted' '2026-10~20~15~1' '2026-11~33~27~1' >"$FIXTURES/created_per_month.tsv"
tsv 'id~created~verified~active~deleted~show_saves~follows~other_marks~days_with_a_mark~first_mark~last_mark' \
  '903~2026-11-29~yes~yes~no~4~2~1~3~2026-11-29~2026-11-30' \
  '902~2026-11-28~no~yes~no~0~0~0~0~~' \
  '901~2026-11-20~yes~no~yes~1~0~0~1~2026-11-21~2026-11-21' >"$FIXTURES/recent_accounts.tsv"
tsv 'month~action~entity_type~marks~accounts' '2026-11~follow~artist~2~1' '2026-11~save~show~5~2' >"$FIXTURES/marks_per_month.tsv"
tsv 'month~accounts_with_a_mark~marks' '2026-11~2~8' >"$FIXTURES/active_per_month.tsv"
tsv 'record~state~first_day~last_day' 'active days~recorded~2026-11-10~2026-11-30' \
  'sign-up steps~not recorded yet (no table)~not_recorded~not_recorded' \
  'visitor actions~recorded~2026-11-17~2026-11-30' >"$FIXTURES/recording.tsv"
tsv 'week_start~sign_ups~weekly_active' '2026-11-23~7~5' >"$FIXTURES/weekly.tsv"
tsv 'window_start~window_coverage~active_28d' '2026-11-03~partial~6' >"$FIXTURES/activity_now.tsv"
tsv 'within_days~accounts~returned' '7~53~9' >"$FIXTURES/returned.tsv"
tsv 'client~links_read_last_7_days' 'any client~3' >"$FIXTURES/calendar_links.tsv"
tsv 'type~sent~marked_read' 'all types~12~4' >"$FIXTURES/notifications.tsv"
tsv 'week_start~step~source~total~week_days' >"$FIXTURES/signup_steps.tsv"
tsv 'week_start~ticket_links_clicked~week_days' '2026-11-23~61~full' >"$FIXTURES/visitor_actions.tsv"
# A header with no rows: no admin marks.
tsv 'action~marks~last_mark' >"$FIXTURES/admin_marks.tsv"

# Railway's URL carries no sslmode, so production's default applies.
PROD_URL="postgres://${USER_ENCODED}:${PASSWORD_ENCODED}@${DB_HOST}:6543/fixture_db"
RAILWAY_JSON="$TMP/railway.json"
printf '{"DATABASE_PUBLIC_URL":"%s","RAILWAY_ENVIRONMENT_NAME":"production","RAILWAY_PROJECT_NAME":"fixture-project","PGPASSWORD":"x"}\n' \
  "$PROD_URL" >"$RAILWAY_JSON"

export STUB_FIXTURES="$FIXTURES" STUB_READ_DATE="$READ_DATE" STUB_RAILWAY_JSON="$RAILWAY_JSON"

# without <command>: a PATH holding links to every command the script and the
# stubs use (the stub where there is one) except <command>, so a missing
# binary can be simulated on a machine that has it.
BASE_COMMANDS=(bash env cat cp grep tr dirname mkdir mktemp rm ln awk git date python3 psql railway)
without() {
  local dir="$TMP/without-$1" cmd real
  rm -rf "$dir"
  mkdir -p "$dir"
  for cmd in "${BASE_COMMANDS[@]}"; do
    [ "$cmd" != "$1" ] || continue
    if [ -x "$STUB_BIN/$cmd" ]; then real="$STUB_BIN/$cmd"; else real="$(command -v "$cmd")" || continue; fi
    ln -s "$real" "$dir/$cmd"
  done
  printf '%s' "$dir"
}

# --- Harness ---------------------------------------------------------------------

# run [args...]: a fresh log directory, then the script with the stubs first on
# PATH; sets STATUS, STDOUT, STDERR. RUN_PATH and RUN_SHELL_FLAGS override;
# RUN_ENV is one NAME=value for variables bash will not take as a prefix
# (SHELLOPTS is read-only inside bash).
run() {
  # A production caller holds no URL variable, so FIXTURE_DB_URL is dropped
  # there; otherwise every child would inherit it from this harness.
  local drop=()
  case " $* " in *" --production "*) drop=(-u FIXTURE_DB_URL) ;; esac
  STUB_LOG_DIR="$(mktemp -d "$TMP/log.XXXXXX")"
  export STUB_LOG_DIR
  PATH="${RUN_PATH:-$STUB_BIN:$PATH}" env ${drop[@]+"${drop[@]}"} ${RUN_ENV:+"$RUN_ENV"} "$BASH" ${RUN_SHELL_FLAGS:+"$RUN_SHELL_FLAGS"} "$UNDER_TEST" "$@" \
    >"$TMP/stdout" 2>"$TMP/stderr"
  STATUS=$?
  STDOUT="$(<"$TMP/stdout")"
  STDERR="$(<"$TMP/stderr")"
}

expect_status() {
  [ "$STATUS" -eq "$1" ] || fail "expected exit $1, got $STATUS; stderr: $STDERR"
}

expect_stderr() {
  printf '%s' "$STDERR" | grep -Fq -- "$1" || fail "expected stderr to contain: $1 (stderr: $STDERR)"
}

expect_line() {
  grep -Fxq -- "$2" "$1" 2>/dev/null || fail "expected $(basename "$1") to contain the line: $2"
}

expect_no_psql() {
  [ ! -e "$STUB_LOG_DIR/psql.argv" ] || fail "psql ran"
}

# expect_no_secret <file>...: no form of the URL, user or password in any of
# the files (each may be absent). One grep per file; the secrets are named
# only on a hit.
expect_no_secret() {
  local file secret
  for file in "$@"; do
    [ -e "$file" ] || continue
    grep -Fq -f "$SECRETS_FILE" -- "$file" || continue
    for secret in "${SECRETS[@]}"; do
      if grep -Fq -- "$secret" "$file"; then fail "$(basename "$file") contains '$secret'"; fi
    done
  done
}

# The host is printed to stderr by design, but never passed as an argument.
expect_no_host_in_argv() {
  local file
  for file in "$STUB_LOG_DIR/psql.argv" "$STUB_LOG_DIR/railway.argv"; do
    if [ -e "$file" ] && grep -Fq -- "$DB_HOST" "$file"; then fail "$(basename "$file") names the host"; fi
  done
}

# Every place output can land, apart from psql.env, which is the intended
# channel for the credential.
expect_no_secret_anywhere() {
  expect_no_secret "$TMP/stdout" "$TMP/stderr" "$STUB_LOG_DIR/psql.argv" "$STUB_LOG_DIR/railway.argv" \
    "$STUB_LOG_DIR/awk.env" "$STUB_LOG_DIR/git.env" \
    "$STUB_LOG_DIR/psql.stdin" "$@"
}

OUT="$TMP/out"
DOC="$OUT/accounts-snapshot-${READ_DATE}.md"
export FIXTURE_DB_URL="$GOOD_URL"

# --- Target selection --------------------------------------------------------------

CASE="no target is refused"
run --out "$OUT"
expect_status 1
expect_stderr "a target is required: pass --production or --database-url-env NAME"
[ ! -e "$OUT" ] || fail "a refused run created the output directory"

CASE="both targets are refused"
run --production --database-url-env FIXTURE_DB_URL --out "$OUT"
expect_status 1
expect_stderr "--production and --database-url-env are exclusive"
expect_no_psql
[ ! -e "$STUB_LOG_DIR/railway.argv" ] || fail "railway ran"

CASE="a URL given where the variable NAME belongs is refused and not echoed"
run --database-url-env "$GOOD_URL" --out "$OUT"
expect_status 1
expect_stderr "takes the NAME of an environment variable"
expect_no_secret_anywhere

CASE="a URL given as a bare argument is refused and not echoed"
run "$GOOD_URL" --out "$OUT"
expect_status 1
expect_stderr "unknown argument: an argument (not shown)"
expect_no_secret_anywhere

CASE="an unknown flag is named"
run --database-url-env FIXTURE_DB_URL --force
expect_status 1
expect_stderr "unknown argument: '--force'"

CASE="an unset variable is refused"
run --database-url-env FIXTURE_UNSET_URL --out "$OUT"
expect_status 1
expect_stderr "the environment variable FIXTURE_UNSET_URL is unset or empty"
expect_no_psql

CASE="an empty variable is refused"
FIXTURE_EMPTY_URL="" run --database-url-env FIXTURE_EMPTY_URL --out "$OUT"
expect_status 1
expect_stderr "the environment variable FIXTURE_EMPTY_URL is unset or empty"

# --- Missing binaries --------------------------------------------------------------

CASE="a missing psql is refused"
RUN_PATH="$(without psql)" run --database-url-env FIXTURE_DB_URL --out "$OUT"
expect_status 1
expect_stderr "psql not found on PATH"

CASE="a missing python3 is refused"
RUN_PATH="$(without python3)" run --database-url-env FIXTURE_DB_URL --out "$OUT"
expect_status 1
expect_stderr "python3 not found on PATH"

CASE="a missing railway is refused for --production only"
RUN_PATH="$(without railway)" run --production --out "$OUT"
expect_status 1
expect_stderr "railway not found on PATH"
RUN_PATH="$(without railway)" run --database-url-env FIXTURE_DB_URL --out "$TMP/no-railway-out"
expect_status 0

# --- Malformed URLs ------------------------------------------------------------------

# bad_url <case> <url> <expected stderr>: refused, nothing read, nothing leaked.
bad_url() {
  CASE="malformed URL: $1"
  BAD_DB_URL="$2" run --database-url-env BAD_DB_URL --out "$TMP/bad-out"
  expect_status 1
  expect_stderr "$3"
  expect_no_psql
  [ ! -e "$TMP/bad-out/accounts-snapshot-${READ_DATE}.md" ] || fail "a doc was written"
  expect_no_secret_anywhere
}
bad_url "another scheme" "mysql://${USER_ENCODED}:${PASSWORD_ENCODED}@${DB_HOST}/fixture_db" "is not a postgres:// or postgresql:// URL"
bad_url "no host" "postgres://${USER_ENCODED}:${PASSWORD_ENCODED}@/fixture_db" "has no host"
bad_url "two hosts" "postgres://${USER_ENCODED}:${PASSWORD_ENCODED}@${DB_HOST},other.invalid/fixture_db" "has no host, or more than one"
bad_url "a port that is not a number" "postgres://${USER_ENCODED}:${PASSWORD_ENCODED}@${DB_HOST}:x99/fixture_db" "could not be parsed"
bad_url "no user" "postgres://:${PASSWORD_ENCODED}@${DB_HOST}/fixture_db" "names no user"
bad_url "no database" "postgres://${USER_ENCODED}:${PASSWORD_ENCODED}@${DB_HOST}:5432" "names no database"
bad_url "a password as a query parameter" "postgres://${USER_ENCODED}@${DB_HOST}/fixture_db?password=${PASSWORD_ENCODED}" "carries the query parameter password; only sslmode is supported"
bad_url "an unknown sslmode" "postgres://${USER_ENCODED}:${PASSWORD_ENCODED}@${DB_HOST}/fixture_db?sslmode=${PASSWORD_ENCODED}" "has an sslmode libpq does not accept"
bad_url "whitespace" "postgres://${USER_ENCODED}:${PASSWORD_ENCODED} @${DB_HOST}/fixture_db" "holds whitespace or a control character"
bad_url "a NUL byte once decoded" "postgres://${USER_ENCODED}:Zq7%00x@${DB_HOST}/fixture_db" "has a password holding a NUL byte"
bad_url "not a URL" "Zq7-not-a-url" "is not a postgres:// or postgresql:// URL"

# --- A complete read from an environment variable -------------------------------------

CASE="a read through --database-url-env: settings reach psql through the environment only"
PGSERVICE=fixture-service PGOPTIONS="-c default_transaction_read_only=off" PGPORT=1 \
  run --database-url-env FIXTURE_DB_URL --out "$OUT"
expect_status 0
[ "$STDOUT" = "$DOC" ] || fail "stdout should be the doc path, got: $STDOUT"
[ -f "$DOC" ] || fail "no doc at $DOC"
[ "$(grep -c '^cwd=' "$STUB_LOG_DIR/psql.argv")" = "1" ] || fail "expected one psql call"
expect_line "$STUB_LOG_DIR/psql.env" "PGUSER=$USER_DECODED"
expect_line "$STUB_LOG_DIR/psql.env" "PGPASSWORD=$PASSWORD_DECODED"
expect_line "$STUB_LOG_DIR/psql.env" "PGHOST=$DB_HOST"
expect_line "$STUB_LOG_DIR/psql.env" "PGPORT=6543"
expect_line "$STUB_LOG_DIR/psql.env" "PGDATABASE=fixture_db"
expect_line "$STUB_LOG_DIR/psql.env" "PGSSLMODE=disable"
expect_line "$STUB_LOG_DIR/psql.env" "PGCONNECT_TIMEOUT=10"
expect_line "$STUB_LOG_DIR/psql.env" "PGAPPNAME=accounts-snapshot"
expect_line "$STUB_LOG_DIR/psql.env" "$EXPECTED_PGOPTIONS"
if grep -q '^PGSERVICE=' "$STUB_LOG_DIR/psql.env"; then fail "the caller's PGSERVICE reached psql"; fi
if grep -q '^FIXTURE_DB_URL=' "$STUB_LOG_DIR/psql.env"; then fail "the URL variable reached psql's environment"; fi
[ -s "$STUB_LOG_DIR/git.env" ] || fail "the git stub did not run, so git's environment went unchecked"
if grep -q '^FIXTURE_DB_URL=' "$STUB_LOG_DIR/git.env"; then fail "the URL variable reached git's environment"; fi
# -F tab and footer=off make each result a bare TSV; without them a real psql
# adds a "(N rows)" line the renderer would count as an account.
for flag in -X -q -A -F $'\t' -P footer=off -f - ON_ERROR_STOP=1 --single-transaction; do
  grep -Fxq -- "$flag" "$STUB_LOG_DIR/psql.argv" || fail "psql argv lacks $flag"
done
expect_no_host_in_argv
expect_no_secret_anywhere "$DOC"
expect_stderr "target: the database in \$FIXTURE_DB_URL, host $DB_HOST port 6543, sslmode disable"
if grep -Fq "$DB_HOST" "$DOC"; then fail "the doc names the host"; fi
if [ -n "$(find "$OUT" -name '.accounts-snapshot.*')" ]; then fail "a staging file was left in the output directory"; fi

CASE="the doc holds the tables rendered from psql's results"
expect_line "$DOC" "# Accounts snapshot $READ_DATE"
expect_line "$DOC" "- Read at: ${READ_DATE}T10:20:30Z (UTC)"
expect_line "$DOC" '- Target: the database named by the environment variable `FIXTURE_DB_URL`'
for heading in "## 1. Totals" "## 2. Non-admin accounts created per month" \
  "## 3. The 3 most recently created non-admin accounts" \
  "## 4. Non-admin marks per month, by action and entity type" \
  "## 5. Non-admin accounts with any mark, per month" \
  "## 6. Admin accounts' marks by action (scale only)" \
  "## 7. What is recorded, and since when" "## 8. Weekly sign-ups and activity" \
  "## 9. Active and engaged accounts at this read" "## 10. Accounts that returned after sign-up" \
  "## 11. Calendar links read, by client" "## 12. In-app notifications, last 28 days" \
  "## 13. Sign-up steps by week and source" "## 14. Visitor actions by week"; do
  expect_line "$DOC" "$heading"
done
expect_line "$DOC" "| all_rows | admin | non_admin | non_admin_not_deleted | non_admin_verified | non_admin_plus_address |"
expect_line "$DOC" "| ---: | ---: | ---: | ---: | ---: | ---: |"
expect_line "$DOC" "| 57 | 4 | 53 | 51 | 40 | 3 |"
expect_line "$DOC" "| month | created | verified | deleted |"
expect_line "$DOC" "| --- | ---: | ---: | ---: |"
expect_line "$DOC" "| 2026-11 | 33 | 27 | 1 |"
expect_line "$DOC" "| ---: | --- | --- | --- | --- | ---: | ---: | ---: | ---: | --- | --- |"
expect_line "$DOC" "| 903 | 2026-11-29 | yes | yes | no | 4 | 2 | 1 | 3 | 2026-11-29 | 2026-11-30 |"
expect_line "$DOC" "| 902 | 2026-11-28 | no | yes | no | 0 | 0 | 0 | 0 |  |  |"
expect_line "$DOC" "50 non-admin account(s) are not listed."
grep -Fq -- "- **Every count is of rows that exist at the read.**" "$DOC" || fail "the doc lacks the surviving-rows note"
expect_line "$DOC" "| 2026-11 | save | show | 5 | 2 |"
expect_line "$DOC" "| 2026-11 | 2 | 8 |"
expect_line "$DOC" "| action | marks | last_mark |"
expect_line "$DOC" "_No rows._"
expect_line "$DOC" "| 2026-11-23 | 7 | 5 |"
expect_line "$DOC" "**Partial window:** recording covers only part of the 28 days (first recorded day 2026-11-10, last 2026-11-30), so active and engaged are too low."
expect_line "$DOC" "Sign-up steps: not recorded yet (no table)."
expect_line "$DOC" "The first recorded day is 2026-11-17 and the last is 2026-11-30."
expect_line "$DOC" "| 2026-11-23 | 61 | full |"
grep -Fq "**A calendar read can be the calendar app refreshing by itself**" "$DOC" || fail "the doc lacks the calendar caveat"

CASE="a second run the same day refuses to overwrite, before reading anything"
before="$(cksum <"$DOC")"
run --database-url-env FIXTURE_DB_URL --out "$OUT"
expect_status 1
expect_stderr "already exists; records are never overwritten"
expect_no_psql
[ "$(cksum <"$DOC")" = "$before" ] || fail "the existing doc changed"

CASE="a trailing slash on --out names the same doc"
run --database-url-env FIXTURE_DB_URL --out "$OUT/"
expect_status 1
expect_stderr "$DOC already exists"

CASE="--totals-only sends no per-account query and writes a doc of its own beside the full one"
run --database-url-env FIXTURE_DB_URL --totals-only --out "$OUT"
expect_status 0
TOTALS_DOC="$OUT/accounts-snapshot-${READ_DATE}-totals.md"
[ "$STDOUT" = "$TOTALS_DOC" ] || fail "stdout should be the totals doc path, got: $STDOUT"
if grep -Fq 'recent_accounts' "$STUB_LOG_DIR/psql.stdin"; then fail "the per-account section was sent to psql"; fi
if grep -Eq '^SELECT u\.id' "$STUB_LOG_DIR/psql.stdin"; then fail "a query selects account ids"; fi
expect_line "$TOTALS_DOC" "- Totals only: the table with a row per account was not read."
expect_line "$TOTALS_DOC" "Left out: this is a totals-only read."
expect_line "$TOTALS_DOC" "| 57 | 4 | 53 | 51 | 40 | 3 |"
# Table cells only: the doc also prints a commit id, which can hold any digits.
if grep -Eq '\| 90[123] \||not listed' "$TOTALS_DOC"; then fail "the totals doc holds an account row"; fi
run --database-url-env FIXTURE_DB_URL --totals-only --out "$OUT"
expect_status 1
expect_stderr "already exists; records are never overwritten"

# --- The SQL fed to psql ----------------------------------------------------------------

CASE="the SQL is SELECT statements only and selects no personal column"
run --database-url-env FIXTURE_DB_URL --out "$TMP/sql-out"
expect_status 0
python3 - "$STUB_LOG_DIR/psql.stdin" "$READ_DATE" <<'PY' || fail "the SQL check failed (see above)"
import re, sys
lines = open(sys.argv[1]).read().splitlines()
problems = []
# Before the first \o the feed may only set variables: these exact values, one
# probe for the three optional tables, and the row source of each. The sources'
# text is SQL, so it is checked with the rest.
first = next(i for i, line in enumerate(lines) if line.startswith("\\o "))
prelude, lines = lines[:first], lines[first:]
probe = ["SELECT to_regclass('user_active_days') IS NOT NULL AS has_active_days,",
         "       to_regclass('signup_step_counts') IS NOT NULL AS has_step_counts,",
         "       to_regclass('visitor_action_counts') IS NOT NULL AS has_action_counts \\gset"]
if [line for line in prelude if not line.startswith("\\")] != probe:
    problems.append("the prelude runs something other than the table probe")
settings = [line for line in prelude if line.startswith("\\")]
sources = ["SELECT user_id, day FROM user_active_days",
           "SELECT NULL::bigint AS user_id, NULL::date AS day WHERE false",
           "SELECT day, step, source, count FROM signup_step_counts",
           "SELECT NULL::date AS day, NULL::text AS step, NULL::text AS source, NULL::bigint AS count WHERE false",
           "SELECT day, action, signed_in, count FROM visitor_action_counts",
           "SELECT NULL::date AS day, NULL::text AS action, NULL::boolean AS signed_in, NULL::bigint AS count WHERE false"]
rows = ["\\set %s_rows '%s'" % (name, source) for name, source in zip(["day", "day", "step", "step", "action", "action"], sources)]
if [line for line in settings if re.match(r"\\set (day|step|action)_rows ", line)] != rows:
    problems.append("the row sources are not the six expected ones")
others = [line for line in settings if not re.match(r"\\set (day|step|action)_rows ", line)]
if others != [
        "\\set read_date '%s'" % sys.argv[2], "\\set weeks '12'", "\\set window_days '28'", "\\set active_days '2'",
        "\\if :has_active_days", "\\else", "\\endif", "\\if :has_step_counts", "\\else", "\\endif",
        "\\if :has_action_counts", "\\else", "\\endif"]:
    problems.append("the prelude's settings are %r" % settings)
meta = [line for line in lines if line.startswith("\\")]
if [line.split()[0] for line in meta] != ["\\o"] * 14:
    problems.append("expected fourteen \\o lines and no other meta-command, got %r" % meta)
sql = "\n".join(line for line in lines if not line.startswith("\\"))
statements = [s.strip() for s in sql.split(";") if s.strip()]
if len(statements) != 14:
    problems.append("expected 14 statements, got %d" % len(statements))
for statement in statements:
    if not re.match(r"(SELECT|WITH)\b", statement):
        problems.append("a statement starts with neither SELECT nor WITH: %.40r" % statement)
if not re.search(r"ORDER BY created_at DESC, id DESC\s+LIMIT 50\b", sql):
    problems.append("the recent-accounts query no longer lists the 50 newest accounts")
if "count(*) FILTER (WHERE NOT is_admin AND email_verified) AS non_admin_verified" not in sql:
    problems.append("non_admin_verified no longer counts every verified non-admin account")
if re.search(r"(?<!count\()\*(?! interval '1 week')", sql):
    problems.append("the SQL selects * somewhere other than count(*)")
# email is read once, inside the plus-address count.
plus_count = "count(*) FILTER (WHERE NOT is_admin AND email LIKE '%+%') AS non_admin_plus_address"
if sql.count(plus_count) != 1:
    problems.append("the plus-address count is missing or changed")
# An allowlist, so it fails closed: outside string literals, every identifier
# must be one of these keywords, functions, tables, aliases and columns. A
# column added to a query, personal or not, fails here until it is added
# deliberately, and so does any keyword that writes.
code = re.sub(r"'[^']*'", "''", sql.replace(plus_count, "count(*) AS non_admin_plus_address")
              + "\n" + "\n".join(sources))
allowed = set("""
select from where and or not is null as filter distinct group by order desc limit
join left on case when then else end in count min max to_char date_trunc date
users user_bookmarks u b
id user_id created_at is_admin deleted_at email_verified is_active action entity_type
all_rows admin non_admin non_admin_not_deleted non_admin_verified
non_admin_plus_address month created verified deleted active show_saves follows
other_marks days_with_a_mark first_mark last_mark marks accounts accounts_with_a_mark
with cross exists having between union all any in array unnest grouping sets
coalesce sum round array_position generate_series interval false true boolean text bigint
user_active_days signup_step_counts visitor_action_counts calendar_tokens calendar_feed_reads notification_log
day step source token_id client first_read_at last_read_at entity_type channel sent_at read_at
day_rows step_rows read_date weeks window_days active_days has_active_days has_step_counts
action_rows has_action_counts signed_in actions
ticket_links_clicked list_players_opened pages_shared calendar_adds listen_links_clicked
ticket_links_clicked_signed_in list_players_opened_signed_in pages_shared_signed_in
calendar_adds_signed_in listen_links_clicked_signed_in
days bounds account_days periods spans coverage flags returns cohorts tallies steps named
a c d f g h m n r s t v w monday
record state first_day last_day week_start period_end window_start week_days window_coverage
marked calendar calendar_unplaced first_returns last_day least returned_after horizon measured returned missing
sign_ups weekly_active active_28d engaged_28d_at_least engaged_28d_unknown
measured_7d returned_7d measured_30d returned_30d
visited_last_7_days last_7_days_coverage engaged_28d engaged_with_a_mark engaged_by_calendar_only
within_days outside_recording too_new returned_percent
links_read_last_7_days links_read_last_28_days
type sent marked_read accounts_sent accounts_marking_read total
""".split())
for word in sorted(set(re.findall(r"[a-z_][a-z0-9_]*", code.lower())) - allowed):
    problems.append("the SQL names %s, which is not on the allowlist" % word)
# A bare table name or alias in an expression is the whole row, every personal
# column included, so both may appear only where they are declared or before a dot.
tables = "users|user_bookmarks|calendar_tokens|calendar_feed_reads|notification_log|user_active_days|signup_step_counts|visitor_action_counts"
for match in re.finditer(r"(?<!\.)\b(?:[a-z]|" + tables + r")\b(?!\.)", code, re.I):
    before = code[:match.start()]
    declared = r"\b(FROM|JOIN)\s+$" if len(match.group()) > 1 else r"\b(FROM|JOIN)\s+\w+\s+$|\)\s+(AS\s+)?$|\bh\($"
    if not re.search(declared, before, re.I):
        problems.append("%s is used as a whole row near %r" % (match.group(), code[max(0, match.start() - 30):match.end() + 10]))
# Admin accounts: each \o file's statement must filter as its section says.
# totals splits admin and non-admin in its FILTERs, so every non-admin column
# carries NOT is_admin; admin_marks reads admins only; the rest exclude admins
# in a WHERE, except recording (first and last day only), signup_steps and
# visitor_actions (no account in either table).
sections = [line.split()[1].rsplit(".", 1)[0] for line in meta]
rules = {
    "totals": lambda st: len(re.findall(r"FILTER \(WHERE NOT is_admin\b", st)) == 4,
    "created_per_month": lambda st: re.search(r"\bWHERE NOT is_admin\b", st),
    "recent_accounts": lambda st: re.search(r"\bWHERE NOT is_admin\b", st),
    "marks_per_month": lambda st: re.search(r"\bWHERE NOT u\.is_admin\b", st),
    "active_per_month": lambda st: re.search(r"\bWHERE NOT u\.is_admin\b", st),
    "admin_marks": lambda st: re.search(r"\bWHERE u\.is_admin\b", st) and "NOT u.is_admin" not in st,
    "recording": lambda st: "user_id" not in st,
    "weekly": lambda st: "accounts AS (SELECT id, created_at::date AS created FROM users WHERE NOT is_admin)" in st,
    "activity_now": lambda st: "accounts AS (SELECT id, created_at::date AS created FROM users WHERE NOT is_admin)" in st,
    "returned": lambda st: "accounts AS (SELECT id, created_at::date AS created FROM users WHERE NOT is_admin)" in st,
    "calendar_links": lambda st: re.search(r"\bWHERE NOT u\.is_admin\b", st),
    "notifications": lambda st: re.search(r"\bWHERE NOT u\.is_admin\b", st),
    "signup_steps": lambda st: "user_id" not in st,
    "visitor_actions": lambda st: "user_id" not in st,
}
if sorted(sections) != sorted(rules):
    problems.append("the sections are %r" % sections)
for section, statement in zip(sections, statements):
    if section in rules and not rules[section](statement):
        problems.append("%s does not filter admin accounts as it should" % section)
for problem in problems:
    print("  " + problem)
sys.exit(1 if problems else 0)
PY

CASE="the email-only notification types match the backend's"
python3 - "$SCRIPT_DIR/.." "$STUB_LOG_DIR/psql.stdin" <<'PY' || fail "the notification types differ (see above)"
import re, sys
root, feed = sys.argv[1], open(sys.argv[2]).read()
service = open(root + "/backend/internal/services/notification/filter_service.go").read()
model = open(root + "/backend/internal/models/notification/notification_filter.go").read()
block = re.search(r"var emailLaneAlertTypes = \[\]string\{(.*?)\n\}", service, re.S).group(1)
backend = {re.search(name + r'\s+= "([a-z_]+)"', model).group(1) for name in re.findall(r"notificationm\.(\w+)", block)}
listed = set(re.findall(r"'([a-z_]+)'", re.search(r"n\.entity_type IN \((.*?)\)", feed).group(1)))
if not backend or backend != listed:
    print("  the backend lists %s, the script %s" % (sorted(backend), sorted(listed)))
    sys.exit(1)
hidden = re.search(r'NotificationChannelEmailOnly = "([a-z_]+)"', model).group(1)
if "n.channel <> '%s'" % hidden not in feed:
    print("  the script counts %s rows, which the bell hides" % hidden)
    sys.exit(1)
PY

CASE="there is one column pair for each action the backend counts"
python3 - "$SCRIPT_DIR/.." "$STUB_LOG_DIR/psql.stdin" <<'PY' || fail "the visitor actions differ (see above)"
import re, sys
root, feed = sys.argv[1], open(sys.argv[2]).read()
service = open(root + "/backend/internal/services/visitoractions/visitoractions.go").read()
backend = sorted(re.findall(r'^\s+Action\w+\s+(?:Action\s+)?= "([a-z_]+)"', service, re.M))
listed = sorted(re.findall(r"a\.action = '([a-z_]+)'\)", feed))
signed_in = sorted(re.findall(r"a\.action = '([a-z_]+)' AND a\.signed_in\)", feed))
if not backend or backend != listed or backend != signed_in:
    print("  the backend counts %s, the script reads %s and signed in %s" % (backend, listed, signed_in))
    sys.exit(1)
PY

# --- Failures that leave no doc -----------------------------------------------------------

CASE="a psql failure leaves no doc and shows psql's message with the credential redacted"
STUB_PSQL_FAIL=1 run --database-url-env FIXTURE_DB_URL --out "$TMP/fail-out"
expect_status 1
expect_stderr "psql failed (exit 2); nothing was written"
expect_stderr 'password authentication failed for user "<redacted>" (sent <redacted>)'
[ -z "$(ls -A "$TMP/fail-out" 2>/dev/null)" ] || fail "the failed run left files: $(ls -A "$TMP/fail-out")"
expect_no_secret_anywhere

CASE="psql exiting 0 without a section's result leaves no doc"
STUB_PSQL_SKIP=marks_per_month run --database-url-env FIXTURE_DB_URL --out "$TMP/skip-out"
expect_status 1
expect_stderr "psql exited 0 but wrote no marks_per_month result; nothing was written"
[ -z "$(ls -A "$TMP/skip-out" 2>/dev/null)" ] || fail "the failed run left files"

CASE="a doc that appears during the read is not replaced"
RACE_DOC="$TMP/race-out/accounts-snapshot-${READ_DATE}.md"
STUB_PSQL_CREATE="$RACE_DOC" run --database-url-env FIXTURE_DB_URL --out "$TMP/race-out"
expect_status 1
expect_stderr "could not create $RACE_DOC ("
expect_stderr "if it appeared during the run, it was not overwritten"
[ "$(cat "$RACE_DOC")" = "written by another run" ] || fail "the doc that appeared during the run was replaced"
if [ -n "$(find "$TMP/race-out" -name '.accounts-snapshot.*')" ]; then fail "a staging file was left behind"; fi

# Both a trace (-x) and an echo of each line run (-v) are checked, on a read
# that succeeds, one where psql fails, and a production read.
for flags in -x -v -xv; do
  CASE="nothing secret is printed under bash $flags"
  RUN_SHELL_FLAGS=$flags run --database-url-env FIXTURE_DB_URL --out "$TMP/trace$flags-out"
  expect_status 0
  expect_no_secret_anywhere "$TMP/trace$flags-out/accounts-snapshot-${READ_DATE}.md"
  RUN_SHELL_FLAGS=$flags STUB_PSQL_FAIL=1 run --database-url-env FIXTURE_DB_URL --out "$TMP/trace$flags-fail-out"
  expect_status 1
  expect_no_secret_anywhere
  RUN_SHELL_FLAGS=$flags run --production --out "$TMP/trace$flags-prod-out"
  expect_status 0
  expect_no_secret_anywhere
done
CASE="nothing secret is printed with SHELLOPTS=xtrace:verbose"
RUN_ENV=SHELLOPTS=xtrace:verbose run --database-url-env FIXTURE_DB_URL --out "$TMP/shellopts-out"
expect_status 0
expect_no_secret_anywhere

CASE="a doc path that is a dangling symlink is refused before reading"
mkdir -p "$TMP/link-out"
ln -s "$TMP/nowhere" "$TMP/link-out/accounts-snapshot-${READ_DATE}.md"
run --database-url-env FIXTURE_DB_URL --out "$TMP/link-out"
expect_status 1
expect_stderr "already exists; records are never overwritten"
expect_no_psql

CASE="a URL that is not UTF-8 is refused without a traceback"
BAD_DB_URL="$(printf 'postgres://u:p\351x@%s/fixture_db' "$DB_HOST")" run --database-url-env BAD_DB_URL --out "$TMP/utf8-out"
expect_status 1
expect_stderr "the URL in \$BAD_DB_URL is not valid UTF-8"
if printf '%s' "$STDERR" | grep -q 'Traceback'; then fail "a Python traceback was printed"; fi
expect_no_psql

# The awk and git stubs log their environment, so these show the credential
# reaches no process but psql even when export-all is on or the names it is
# stored under were already exported.
CASE="nothing secret reaches another process under bash -a"
RUN_SHELL_FLAGS=-a run --production --out "$TMP/allexport-out"
expect_status 0
[ -s "$STUB_LOG_DIR/awk.env" ] || fail "the awk stub did not run"
expect_no_secret_anywhere
CASE="nothing secret reaches another process when CONN_PGPASSWORD was already exported"
CONN_PGPASSWORD=preset CONN_PGUSER=preset run --database-url-env FIXTURE_DB_URL --out "$TMP/preexported-out"
expect_status 0
expect_no_secret_anywhere

CASE="a URL given as --out is refused and not echoed"
run --database-url-env FIXTURE_DB_URL --out "$GOOD_URL"
expect_status 1
expect_stderr "--out takes a directory, and that value looks like a URL (not shown)"
expect_no_secret_anywhere
[ ! -e "postgres:" ] || fail "a directory named after the URL was created"

CASE="a table that fails to render stops the run and publishes nothing"
STUB_AWK_FAIL=created_per_month.tsv run --database-url-env FIXTURE_DB_URL --out "$TMP/render-out"
expect_status 2
expect_stderr "stub awk: cannot render"
[ -z "$(ls -A "$TMP/render-out" 2>/dev/null)" ] || fail "a failed render left files: $(ls -A "$TMP/render-out")"

# --- Production -------------------------------------------------------------------------------

CASE="--production asks Railway for the production Postgres variables and nothing else"
run --production --out "$TMP/prod-out"
expect_status 0
[ "$(cat "$STUB_LOG_DIR/railway.argv")" = "variables --json -s Postgres -e production" ] \
  || fail "railway was called with: $(cat "$STUB_LOG_DIR/railway.argv")"
expect_line "$STUB_LOG_DIR/psql.env" "PGPASSWORD=$PASSWORD_DECODED"
expect_line "$STUB_LOG_DIR/psql.env" "PGHOST=$DB_HOST"
expect_line "$STUB_LOG_DIR/psql.env" "$EXPECTED_PGOPTIONS"
expect_line "$STUB_LOG_DIR/psql.env" "PGSSLMODE=require"
expect_stderr "target: production (Railway project fixture-project, environment production, service Postgres), host $DB_HOST port 6543, sslmode require"
expect_line "$TMP/prod-out/accounts-snapshot-${READ_DATE}.md" '- Target: production (Railway project `fixture-project`, environment `production`, service `Postgres`, sslmode `require`)'
expect_no_secret_anywhere "$TMP/prod-out/accounts-snapshot-${READ_DATE}.md"
expect_no_host_in_argv
if grep -q '^CONN_\|^RAILWAY_PROJECT=' "$STUB_LOG_DIR/psql.env"; then fail "a helper variable reached psql"; fi

CASE="--expect-project lets the named project through"
run --production --expect-project fixture-project --out "$TMP/prod-project-out"
expect_status 0

for reported in '"RAILWAY_PROJECT_NAME":"another-project",' ''; do
  CASE="--expect-project stops before psql when Railway reports ${reported:-no project}"
  printf '{%s"DATABASE_PUBLIC_URL":"%s","RAILWAY_ENVIRONMENT_NAME":"production"}\n' "$reported" "$PROD_URL" >"$TMP/other-project.json"
  STUB_RAILWAY_JSON="$TMP/other-project.json" run --production --expect-project fixture-project --out "$TMP/prod-other-project-out"
  expect_status 1
  expect_stderr ", not fixture-project; nothing was read"
  expect_no_psql
  expect_no_secret_anywhere
done

CASE="--expect-project without --production is refused"
run --database-url-env FIXTURE_DB_URL --expect-project fixture-project --out "$TMP/expect-out"
expect_status 1
expect_stderr "--expect-project goes with --production"
expect_no_psql

CASE="the caller's TLS settings reach psql and win over production's default; other PG* settings do not"
PGSSLMODE=verify-full PGCHANNELBINDING=require PGSERVICE=fixture-service run --production --out "$TMP/prod-tls-out"
expect_status 0
expect_line "$STUB_LOG_DIR/psql.env" "PGSSLMODE=verify-full"
expect_line "$STUB_LOG_DIR/psql.env" "PGCHANNELBINDING=require"
if grep -q '^PGSERVICE=' "$STUB_LOG_DIR/psql.env"; then fail "the caller's PGSERVICE reached psql"; fi

CASE="an sslmode in the URL wins over the caller's"
PGSSLMODE=verify-full run --database-url-env FIXTURE_DB_URL --out "$TMP/url-tls-out"
expect_status 0
expect_line "$STUB_LOG_DIR/psql.env" "PGSSLMODE=disable"

CASE="--production keeps a caller's stronger sslmode over the URL's"
printf '{"DATABASE_PUBLIC_URL":"%s?sslmode=require","RAILWAY_ENVIRONMENT_NAME":"production"}\n' "$PROD_URL" >"$TMP/require-url.json"
PGSSLMODE=verify-full STUB_RAILWAY_JSON="$TMP/require-url.json" run --production --out "$TMP/prod-stronger-caller-out"
expect_status 0
expect_line "$STUB_LOG_DIR/psql.env" "PGSSLMODE=verify-full"

CASE="--production takes the URL's sslmode when it is the stronger"
printf '{"DATABASE_PUBLIC_URL":"%s?sslmode=verify-full","RAILWAY_ENVIRONMENT_NAME":"production"}\n' "$PROD_URL" >"$TMP/full-url.json"
PGSSLMODE=require STUB_RAILWAY_JSON="$TMP/full-url.json" run --production --out "$TMP/prod-stronger-url-out"
expect_status 0
expect_line "$STUB_LOG_DIR/psql.env" "PGSSLMODE=verify-full"

for weak in disable allow prefer; do
  CASE="--production refuses a caller's PGSSLMODE=$weak"
  PGSSLMODE=$weak run --production --out "$TMP/prod-weak-$weak-out"
  expect_status 1
  expect_stderr "a production read must be encrypted, but sslmode is $weak"
  expect_no_psql
done

CASE="--production refuses an sslmode=disable in Railway's URL"
printf '{"DATABASE_PUBLIC_URL":"%s","RAILWAY_ENVIRONMENT_NAME":"production"}\n' "$GOOD_URL" >"$TMP/weak-url.json"
STUB_RAILWAY_JSON="$TMP/weak-url.json" run --production --out "$TMP/prod-weak-url-out"
expect_status 1
expect_stderr "a production read must be encrypted, but sslmode is disable"
expect_no_psql

CASE="--production refuses PGCHANNELBINDING=disable"
PGCHANNELBINDING=disable run --production --out "$TMP/prod-cb-out"
expect_status 1
expect_stderr "refuses PGCHANNELBINDING=disable"
expect_no_psql

CASE="a URL without sslmode read through --database-url-env keeps libpq's default"
NO_SSL_URL="$PROD_URL" run --database-url-env NO_SSL_URL --out "$TMP/no-ssl-out"
expect_status 0
if grep -q '^PGSSLMODE=' "$STUB_LOG_DIR/psql.env"; then fail "an sslmode was set"; fi

CASE="a Railway answer without a project name is read and labelled so"
printf '{"DATABASE_PUBLIC_URL":"%s","RAILWAY_ENVIRONMENT_NAME":"production"}\n' "$PROD_URL" >"$TMP/no-project.json"
STUB_RAILWAY_JSON="$TMP/no-project.json" run --production --out "$TMP/prod-no-project-out"
expect_status 0
expect_line "$TMP/prod-no-project-out/accounts-snapshot-${READ_DATE}.md" '- Target: production (Railway project `(not reported)`, environment `production`, service `Postgres`, sslmode `require`)'


CASE="--production refuses a Railway answer for another environment"
printf '{"DATABASE_PUBLIC_URL":"%s","RAILWAY_ENVIRONMENT_NAME":"stage"}\n' "$GOOD_URL" >"$TMP/stage.json"
STUB_RAILWAY_JSON="$TMP/stage.json" run --production --out "$TMP/prod-stage-out"
expect_status 1
expect_stderr "railway reported environment stage, not production; nothing was read"
expect_no_psql
expect_no_secret_anywhere

CASE="--production refuses an answer that does not name its environment"
printf '{"DATABASE_PUBLIC_URL":"%s"}\n' "$GOOD_URL" >"$TMP/unnamed.json"
STUB_RAILWAY_JSON="$TMP/unnamed.json" run --production --out "$TMP/prod-unnamed-out"
expect_status 1
expect_stderr "railway reported environment none, not production"
expect_no_psql

CASE="--production refuses an answer without the URL"
printf '{"RAILWAY_ENVIRONMENT_NAME":"production"}\n' >"$TMP/no-url.json"
STUB_RAILWAY_JSON="$TMP/no-url.json" run --production --out "$TMP/prod-no-url-out"
expect_status 1
expect_stderr "railway variables carry no DATABASE_PUBLIC_URL"

CASE="--production refuses output that is not JSON"
printf 'not json %s\n' "$GOOD_URL" >"$TMP/not-json.txt"
STUB_RAILWAY_JSON="$TMP/not-json.txt" run --production --out "$TMP/prod-not-json-out"
expect_status 1
expect_stderr "railway variables did not return JSON"
expect_no_secret_anywhere

CASE="--production stops when railway fails, without showing railway's stderr"
STUB_RAILWAY_FAIL=1 run --production --out "$TMP/prod-fail-out"
expect_status 1
expect_stderr "railway variables failed for service Postgres in production"
if printf '%s' "$STDERR" | grep -Fq "stub railway"; then fail "railway's stderr was shown"; fi
expect_no_psql

# --- Default output directory ------------------------------------------------------------------

CASE="without --out the doc goes to docs/research at the repository root"
REPO_FIXTURE="$TMP/a-repo"
mkdir -p "$REPO_FIXTURE/sub"
git -C "$REPO_FIXTURE" init -q
# The subshell keeps its run's STUB_LOG_DIR, so the git check runs inside it.
(
  cd "$REPO_FIXTURE/sub" && run --database-url-env FIXTURE_DB_URL
  [ -s "$STUB_LOG_DIR/git.env" ] || fail "the git stub did not run"
  if grep -q '^FIXTURE_DB_URL=' "$STUB_LOG_DIR/git.env"; then fail "the URL variable reached git's environment"; fi
  expect_no_secret_anywhere
  [ "$FAILURES" -eq 0 ]
) || FAILURES=$((FAILURES + 1))
[ -f "$REPO_FIXTURE/docs/research/accounts-snapshot-${READ_DATE}.md" ] \
  || fail "expected the doc under <repo>/docs/research; stderr: $(cat "$TMP/stderr")"

CASE="without --out in a linked worktree the run is refused"
git -C "$REPO_FIXTURE" -c user.name=fixture -c user.email=fixture@example.invalid commit -q --allow-empty -m fixture
git -C "$REPO_FIXTURE" worktree add -q "$TMP/a-worktree" 2>/dev/null || fail "could not create the fixture worktree"
(cd "$TMP/a-worktree" && run --database-url-env FIXTURE_DB_URL)
grep -Fq "is a linked worktree" "$TMP/stderr" || fail "expected a refusal in a linked worktree: $(cat "$TMP/stderr")"
[ ! -e "$TMP/a-worktree/docs" ] || fail "the refused run wrote into the worktree"

CASE="without --out outside a git checkout the run is refused"
mkdir -p "$TMP/not-a-repo"
(cd "$TMP/not-a-repo" && GIT_CEILING_DIRECTORIES="$TMP" run --database-url-env FIXTURE_DB_URL)
grep -Fq "not inside a git checkout" "$TMP/stderr" || fail "expected a refusal outside a git checkout: $(cat "$TMP/stderr")"

# --- Against a real Postgres ----------------------------------------------------------------------

# Sets PG_ADMIN_URL, or leaves it empty when there is no server to use.
PG_ADMIN_URL=""
start_postgres() {
  local initdb port
  if [ -n "${ACCOUNTS_SNAPSHOT_TEST_DATABASE_URL:-}" ]; then
    case "$ACCOUNTS_SNAPSHOT_TEST_DATABASE_URL" in
      *\?* | *,*) fail "ACCOUNTS_SNAPSHOT_TEST_DATABASE_URL must have one host and no query string" ;;
      postgres://*@127.0.0.1:*/*) PG_ADMIN_URL="$ACCOUNTS_SNAPSHOT_TEST_DATABASE_URL" ;;
      *) fail "ACCOUNTS_SNAPSHOT_TEST_DATABASE_URL must be a postgres:// URL on 127.0.0.1" ;;
    esac
    return
  fi
  # Debian and Ubuntu keep the server binaries off PATH.
  initdb="$(command -v initdb || true)"
  if [ -z "$initdb" ]; then
    for initdb in /usr/lib/postgresql/*/bin/initdb; do :; done
  fi
  PG_BIN="$(dirname "${initdb:-/nonexistent/initdb}")"
  # A client-only install has initdb without the server beside it.
  [ -n "$REAL_PSQL" ] && [ -x "$initdb" ] && [ -x "$PG_BIN/postgres" ] || return 0
  port="$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
  # A socket path has a short length limit, so the server listens on TCP only.
  PG_STOP=stop_postgres
  if "$initdb" -D "$TMP/pgdata" -U postgres --auth=trust --no-sync >"$TMP/initdb.log" 2>&1 \
    && "$PG_BIN/pg_ctl" -D "$TMP/pgdata" -l "$TMP/pg.log" -w \
      -o "-p $port -c listen_addresses=127.0.0.1 -c unix_socket_directories= -c fsync=off" start >"$TMP/pg_ctl.log" 2>&1; then
    PG_ADMIN_URL="postgres://postgres@127.0.0.1:$port/postgres"
  else
    fail "could not start a temporary Postgres: $(tail -n 5 "$TMP/initdb.log" "$TMP/pg.log" 2>/dev/null)"
  fi
}
stop_postgres() { "$PG_BIN/pg_ctl" -D "$TMP/pgdata" -m immediate stop >/dev/null 2>&1 || true; }

DB_NAME="accounts_snapshot_test_$$"
drop_test_db() { sql "$PG_ADMIN_URL" -c "DROP DATABASE IF EXISTS $DB_NAME" >/dev/null 2>&1; }
# sql <url> [psql args...]
sql() {
  local url="$1"
  shift
  "$REAL_PSQL" -X -q -v ON_ERROR_STOP=1 "$url" "$@"
}

# The columns the script reads, typed as the migrations type them. Ids are
# distinctive, so an id in a doc is an id and not a count.
db_schema() {
  cat <<'SQL'
CREATE TABLE users (id SERIAL PRIMARY KEY, email TEXT, is_admin BOOLEAN DEFAULT false, is_active BOOLEAN DEFAULT true,
  email_verified BOOLEAN DEFAULT true, created_at TIMESTAMPTZ, deleted_at TIMESTAMPTZ);
CREATE TABLE user_bookmarks (id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL, entity_type VARCHAR(50) NOT NULL,
  entity_id BIGINT NOT NULL DEFAULT 1, action VARCHAR(50) NOT NULL, created_at TIMESTAMPTZ NOT NULL);
CREATE TABLE calendar_tokens (id SERIAL PRIMARY KEY, user_id INTEGER NOT NULL);
CREATE TABLE calendar_feed_reads (token_id BIGINT NOT NULL, client TEXT NOT NULL,
  first_read_at TIMESTAMPTZ NOT NULL, last_read_at TIMESTAMPTZ NOT NULL, PRIMARY KEY (token_id, client));
CREATE TABLE notification_log (id BIGSERIAL PRIMARY KEY, user_id BIGINT NOT NULL, entity_type VARCHAR(50) NOT NULL,
  channel VARCHAR(20) NOT NULL, sent_at TIMESTAMPTZ NOT NULL, read_at TIMESTAMPTZ);
-- 900001 is an admin with every kind of activity: any figure that counts it is wrong.
INSERT INTO users (id, is_admin, created_at) VALUES
  (900001, true,  '2026-10-20 12:00Z'), (900010, false, '2026-10-20 12:00Z'),
  (900011, false, '2026-10-20 12:00Z'), (900012, false, '2026-10-21 12:00Z'),
  (900013, false, '2026-11-20 12:00Z'), (900014, false, '2026-11-28 12:00Z'),
  (900015, false, '2026-10-01 12:00Z');
-- 900013's save is one second before the window of the week of 2026-11-16, the
-- first in which that account is active.
INSERT INTO user_bookmarks (user_id, entity_type, action, created_at) VALUES
  (900001, 'show', 'save', '2026-11-25 12:00Z'), (900010, 'artist', 'follow', '2026-11-10 12:00Z'),
  (900013, 'show', 'save', '2026-10-25 23:59:59Z');
INSERT INTO calendar_tokens (id, user_id) VALUES (800001, 900001), (800011, 900011), (800012, 900012);
INSERT INTO calendar_feed_reads VALUES
  (800001, 'google', '2026-11-01Z', '2026-11-30 09:00Z'),
  (800011, 'google', '2026-10-31Z', '2026-11-30 09:00Z'),
  (800011, 'apple_ios', '2026-10-01Z', '2026-11-23 23:59:59Z'),
  (800012, 'other', '2026-10-01Z', '2026-11-02 23:59:59Z');
INSERT INTO notification_log (user_id, entity_type, channel, sent_at, read_at) VALUES
  (900010, 'show', 'email', '2026-11-20Z', '2026-11-21Z'), (900011, 'show', 'email', '2026-11-03Z', NULL),
  (900010, 'artist_show_alert', 'in_app', '2026-11-20Z', NULL),
  (900010, 'artist_show_alert', 'email', '2026-11-20Z', NULL),
  (900010, 'comment_reply', 'in_app', '2026-11-02 23:59:59Z', '2026-11-20Z'),
  (900001, 'show', 'email', '2026-11-20Z', '2026-11-21Z');
SQL
}
ACTIVITY_TABLES='CREATE TABLE user_active_days (user_id BIGINT NOT NULL, day DATE NOT NULL, PRIMARY KEY (user_id, day));
CREATE TABLE signup_step_counts (day DATE NOT NULL, step TEXT NOT NULL, source TEXT NOT NULL, count BIGINT NOT NULL, PRIMARY KEY (day, step, source));'
# The real migration, so a column or an action it lacks fails here.
ACTIONS_TABLE="$(cat "$SCRIPT_DIR"/../backend/db/migrations/*_create_visitor_action_counts.up.sql)"

# db_read <case> <out dir> <extra sql> [script args...]: a fresh database, then
# the script over it with the real psql; sets DB_DOC.
db_read() {
  CASE="real Postgres: $1"
  local out="$TMP/$2" extra="$3"
  shift 3
  drop_test_db
  sql "$PG_ADMIN_URL" -c "CREATE DATABASE $DB_NAME" || fail "could not create the test database"
  { db_schema; printf '%s\n' "$extra"; } | sql "${PG_ADMIN_URL%/*}/$DB_NAME" -f - || fail "could not load the test data"
  ACTIVITY_DB_URL="${PG_ADMIN_URL%/*}/$DB_NAME" RUN_PATH="$DB_STUB_BIN:$PATH" \
    run --database-url-env ACTIVITY_DB_URL --out "$out" "$@"
  expect_status 0
  DB_DOC="$STDOUT"
}

start_postgres
if [ -z "$PG_ADMIN_URL" ]; then
  CASE="real Postgres"
  if [ -n "${CI:-}" ]; then fail "no Postgres server binaries, so the SQL was not run"; fi
  echo "accounts-snapshot_test: SKIPPED the real-Postgres cases (no initdb; see the header for ACCOUNTS_SNAPSHOT_TEST_DATABASE_URL)"
else
  if [ -z "$PG_STOP" ]; then PG_STOP=drop_test_db; fi
  DB_STUB_BIN="$TMP/db-bin"
  mkdir -p "$DB_STUB_BIN"
  for name in date awk git; do ln -s "$STUB_BIN/$name" "$DB_STUB_BIN/$name"; done

  # The figures that need no activity table are the same in every case.
  expect_stored_signals() {
    expect_line "$DB_DOC" "| apple_ios | 0 | 1 |"
    expect_line "$DB_DOC" "| google | 1 | 1 |"
    expect_line "$DB_DOC" "| other | 0 | 0 |"
    expect_line "$DB_DOC" "| any client | 1 | 1 |"
    expect_line "$DB_DOC" "| artist_show_alert | 1 | 0 | 1 | 0 |"
    expect_line "$DB_DOC" "| show | 2 | 1 | 2 | 1 |"
    expect_line "$DB_DOC" "| all types | 3 | 1 | 2 | 1 |"
  }
  # Nothing recorded: sign-ups are known, every activity figure is not.
  expect_nothing_recorded() {
    expect_stored_signals
    expect_line "$DB_DOC" "| active days | $1 | not_recorded | not_recorded |"
    expect_line "$DB_DOC" "| sign-up steps | $1 | not_recorded | not_recorded |"
    expect_line "$DB_DOC" "Sign-up steps: $1."
    expect_line "$DB_DOC" "| visitor actions | $1 | not_recorded | not_recorded |"
    expect_line "$DB_DOC" "**Visitor actions: $1.**"
    [ "$(grep -c "$NO_ACTIONS none |\$" "$DB_DOC")" = 12 ] || fail "expected twelve weeks without recorded actions"
    expect_line "$DB_DOC" "| 2026-10-19 | 3 | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | none | none |"
    [ "$(grep -c '| none | none |$' "$DB_DOC")" = 12 ] || fail "expected twelve weeks with nothing recorded"
    expect_line "$DB_DOC" "| 2026-11-03 | none | none | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded |"
    expect_line "$DB_DOC" "| 7 | 6 | 6 | 0 | not_recorded | not_recorded | not_recorded |"
    expect_line "$DB_DOC" "| 30 | 6 | 6 | 0 | not_recorded | not_recorded | not_recorded |"
  }

  NO_ACTIONS='| 2026-[0-9-]* | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded |'
  db_read "every table absent" db-absent "" --totals-only
  expect_nothing_recorded "not recorded yet (no table)"

  db_read "every table empty" db-empty "$ACTIVITY_TABLES $ACTIONS_TABLE"
  expect_nothing_recorded "not recorded yet (no rows)"

  FILLED="$ACTIVITY_TABLES
INSERT INTO user_active_days VALUES (900001, '2026-10-19'), (900001, '2026-11-24'), (900001, '2026-11-25'),
  (900010, '2026-10-22'), (900010, '2026-11-24'), (900010, '2026-11-25'),
  (900011, '2026-11-05'), (900011, '2026-11-28'), (900012, '2026-10-21'), (900012, '2026-11-28'),
  (900013, '2026-11-20'), (900013, '2026-11-21'), (900014, '2026-11-28'), (900014, '2026-11-29'),
  (900015, '2026-10-25');
INSERT INTO signup_step_counts VALUES ('2026-11-17', 'started', 'artist', 3), ('2026-11-18', 'started', 'artist', 2),
  ('2026-11-18', 'created', '/shows/a-private-path', 1), ('2026-11-24', 'first_mark', 'unknown', 4),
  ('2026-11-30', 'started', 'home', 77);"
  db_read "both tables filled" db-filled "$FILLED"
  expect_stored_signals
  expect_line "$DB_DOC" "| active days | recorded | 2026-10-19 | 2026-11-29 |"
  # Before recording, the first recorded week, a week with no day from anyone,
  # a week too new for 30 days, and one too new for 7.
  expect_line "$DB_DOC" "| 2026-10-12 | 0 | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | none | none |"
  expect_line "$DB_DOC" "| 2026-10-19 | 3 | 3 | 0 | 0 | 0 | 3 | 1 | 3 | 2 | full | partial |"
  expect_line "$DB_DOC" "| 2026-10-26 | 0 | not_recorded | 0 | 0 | 0 | 0 | 0 | too_new | too_new | none | partial |"
  expect_line "$DB_DOC" "| 2026-11-16 | 1 | 1 | 1 | 0 | 0 | 1 | 1 | too_new | too_new | full | full |"
  # 900011's Google link was read before that Sunday and after it, but its
  # apple_ios read is inside the window, so it is engaged and not unknown.
  expect_line "$DB_DOC" "| 2026-11-23 | 1 | 4 | 4 | 2 | 0 | too_new | too_new | too_new | too_new | full | full |"
  expect_line "$DB_DOC" "| 2026-11-03 | full | full | 4 | 4 | 2 | 1 | 1 |"
  expect_line "$DB_DOC" "| 7 | 6 | 1 | 1 | 4 | 2 | 50.0 |"
  expect_line "$DB_DOC" "| 30 | 6 | 1 | 2 | 3 | 2 | 66.7 |"
  expect_line "$DB_DOC" "| 2026-11-16 | started | artist | 5 | partial |"
  expect_line "$DB_DOC" "| 2026-11-16 | created | (unexpected value) | 1 | partial |"
  expect_line "$DB_DOC" "| 2026-11-23 | first_mark | unknown | 4 | full |"
  if grep -Eq 'private-path|\| 77 \|' "$DB_DOC"; then fail "a stored path or the unfinished week was printed"; fi
  if grep -Fq "**Partial window:**" "$DB_DOC"; then fail "a fully recorded window is called partial"; fi

  CASE="real Postgres: the weekly table is found by its marker and parses"
  python3 - "$DB_DOC" <<'PY' || fail "the weekly table did not parse (see above)"
import datetime, re, sys
lines = open(sys.argv[1]).read().split("\n")
at = lines.index("<!-- accounts-weekly v1 -->")
rows = []
for line in lines[at + 2:]:
    if not line.startswith("|"):
        break
    rows.append([c.strip() for c in line.strip("|").split("|")])
header, weeks = rows[0], [dict(zip(rows[0], r)) for r in rows[2:]]
ok = header == ("week_start sign_ups weekly_active active_28d engaged_28d_at_least engaged_28d_unknown measured_7d "
                "returned_7d measured_30d returned_30d week_days window_days").split() and len(weeks) == 12
for i, week in enumerate(weeks):
    ok = ok and week["week_start"] == str(datetime.date(2026, 9, 7) + datetime.timedelta(weeks=i))
    ok = ok and {week["week_days"], week["window_days"]} <= {"full", "partial", "none"}
    ok = ok and all(re.fullmatch(r"\d+|not_recorded|too_new", week[name]) for name in header[1:-2])
if not ok:
    print("  %r" % rows)
sys.exit(0 if ok else 1)
PY

  db_read "a calendar link read before and after a past week is unknown for it, engaged now" db-unplaced "$FILLED
DELETE FROM calendar_feed_reads WHERE client = 'apple_ios';"
  expect_line "$DB_DOC" "| 2026-11-23 | 1 | 4 | 4 | 1 | 1 | too_new | too_new | too_new | too_new | full | full |"
  expect_line "$DB_DOC" "| 2026-11-03 | full | full | 4 | 4 | 2 | 1 | 1 |"

  db_read "recording that began inside the window is partial" db-partial "$ACTIVITY_TABLES
INSERT INTO user_active_days VALUES (900010, '2026-11-25'), (900010, '2026-11-26'), (900014, '2026-11-29');"
  expect_line "$DB_DOC" "**Partial window:** recording covers only part of the 28 days (first recorded day 2026-11-25, last 2026-11-29), so active and engaged are too low."
  expect_line "$DB_DOC" "| 2026-11-03 | partial | partial | 2 | 1 | 1 | 1 | 0 |"
  expect_line "$DB_DOC" "| 2026-11-23 | 1 | 2 | 1 | 1 | 0 | too_new | too_new | too_new | too_new | partial | partial |"
  expect_line "$DB_DOC" "| 7 | 6 | 5 | 1 | 0 | none measured | none measured |"

  db_read "a first calendar read inside a past window makes the account engaged in it" db-first-read "$FILLED
DELETE FROM calendar_feed_reads WHERE client = 'apple_ios';
UPDATE calendar_feed_reads SET first_read_at = '2026-11-12Z' WHERE token_id = 800011;"
  expect_line "$DB_DOC" "| 2026-11-23 | 1 | 4 | 4 | 2 | 0 | too_new | too_new | too_new | too_new | full | full |"

  # Recording ran 2026-10-19 to 2026-11-05, so 900013's sign-up on 2026-11-20
  # has no recorded day to return on.
  db_read "after recording stops, figures are partial or not recorded, never zero" db-stopped "$FILLED
DELETE FROM user_active_days WHERE day > '2026-11-05';
INSERT INTO user_active_days VALUES (900010, '2026-11-04'), (900010, '2026-11-05');"
  expect_line "$DB_DOC" "| 2026-11-02 | 0 | 2 | 1 | 0 | 0 | not_recorded | not_recorded | too_new | too_new | partial | partial |"
  expect_line "$DB_DOC" "| 2026-11-16 | 1 | not_recorded | 1 | 1 | 0 | not_recorded | not_recorded | too_new | too_new | none | partial |"
  expect_line "$DB_DOC" "| 2026-11-03 | none | partial | not_recorded | 1 | 1 | 1 | 0 |"
  expect_line "$DB_DOC" "| 7 | 6 | 2 | 1 | 3 | 1 | 33.3 |"
  expect_line "$DB_DOC" "| 30 | 6 | 4 | 2 | 0 | none measured | none measured |"

  db_read "a week in which sign-up steps stopped is partial" db-steps-stopped "$FILLED
DELETE FROM signup_step_counts WHERE day > '2026-11-24';"
  expect_line "$DB_DOC" "| 2026-11-23 | first_mark | unknown | 4 | partial |"
  grep -Fq "The first recorded day is 2026-11-17 and the last is 2026-11-24" "$DB_DOC" || fail "the steps section lacks its recorded days"

  db_read "a sign-up before recording in the week it began is not too new" db-before "$ACTIVITY_TABLES
INSERT INTO user_active_days VALUES (900010, '2026-11-29');
INSERT INTO signup_step_counts VALUES ('2026-11-30', 'started', 'home', 1);"
  expect_line "$DB_DOC" "| 2026-11-23 | 1 | 1 | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | partial | none |"
  grep -Fq "Recorded since 2026-11-30, but no complete week in the last 12 has a recorded step." "$DB_DOC" || fail "steps begun this week are not explained"

  db_read "one recorded day cannot make an account active, and is not a zero" db-one-day "$ACTIVITY_TABLES
INSERT INTO user_active_days VALUES (900010, '2026-11-30');"
  expect_line "$DB_DOC" "| 2026-11-03 | partial | none | 1 | not_recorded | not_recorded | not_recorded | not_recorded |"

  db_read "a table present without the other" db-one-table "CREATE TABLE user_active_days (user_id BIGINT, day DATE);"
  expect_line "$DB_DOC" "| active days | not recorded yet (no rows) | not_recorded | not_recorded |"
  expect_line "$DB_DOC" "| sign-up steps | not recorded yet (no table) | not_recorded | not_recorded |"

  ACTIONS_FILLED="$ACTIONS_TABLE
INSERT INTO visitor_action_counts VALUES
  ('2026-11-02', 'share', 'show', false, 2), ('2026-11-08', 'share', 'artist', true, 1),
  ('2026-11-09', 'ticket_click', 'show', false, 5), ('2026-11-15', 'ticket_click', 'other', false, 4),
  ('2026-11-12', 'ticket_click', 'show', true, 3), ('2026-11-12', 'music_play', 'other', true, 2),
  ('2026-11-12', 'calendar_add', 'scene', false, 6), ('2026-11-12', 'listen_link_click', 'artist', false, 7),
  ('2026-11-12', 'listen_link_click', 'artist', true, 1),"
  db_read "visitor actions by week: before recording, the first week, a full one, an empty one and the unfinished one" db-actions "$ACTIONS_FILLED
  ('2026-11-24', 'share', 'show', true, 8), ('2026-11-30', 'share', 'show', false, 7777);" --totals-only
  expect_line "$DB_DOC" "| visitor actions | recorded | 2026-11-02 | 2026-11-30 |"
  expect_line "$DB_DOC" "The first recorded day is 2026-11-02 and the last is 2026-11-30."
  expect_line "$DB_DOC" "| week_start | ticket_links_clicked | ticket_links_clicked_signed_in | list_players_opened | list_players_opened_signed_in | pages_shared | pages_shared_signed_in | calendar_adds | calendar_adds_signed_in | listen_links_clicked | listen_links_clicked_signed_in | week_days |"
  [ "$(grep -c "$NO_ACTIONS none |\$" "$DB_DOC")" = 9 ] || fail "expected nine weeks without recorded actions"
  expect_line "$DB_DOC" "| 2026-10-26 | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | none |"
  expect_line "$DB_DOC" "| 2026-11-02 | 0 | 0 | 0 | 0 | 3 | 1 | 0 | 0 | 0 | 0 | partial |"
  expect_line "$DB_DOC" "| 2026-11-09 | 12 | 3 | 2 | 2 | 0 | 0 | 6 | 0 | 8 | 1 | full |"
  expect_line "$DB_DOC" "| 2026-11-16 | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | not_recorded | none |"
  expect_line "$DB_DOC" "| 2026-11-23 | 0 | 0 | 0 | 0 | 8 | 8 | 0 | 0 | 0 | 0 | full |"
  if grep -Fq 7777 "$DB_DOC"; then fail "the unfinished week was printed"; fi
  if [ "$(grep -A 2 -Fx '<!-- visitor-actions-weekly v1 -->' "$DB_DOC" | tail -n 1 | cut -c1-14)" != "| week_start |" ]; then fail "the actions table is not under its marker"; fi

  db_read "a week in which visitor actions stopped is partial" db-actions-stopped "$ACTIONS_FILLED
  ('2026-11-24', 'share', 'show', true, 8);"
  expect_line "$DB_DOC" "| 2026-11-23 | 0 | 0 | 0 | 0 | 8 | 8 | 0 | 0 | 0 | 0 | partial |"

  db_read "a week whose Sunday is the last recorded day is full" db-actions-sunday "$ACTIONS_FILLED
  ('2026-11-29', 'share', 'show', true, 8);"
  expect_line "$DB_DOC" "| 2026-11-23 | 0 | 0 | 0 | 0 | 8 | 8 | 0 | 0 | 0 | 0 | full |"

  db_read "a full read lists accounts" db-full "$FILLED"
  grep -Fq "| 900010 |" "$DB_DOC" || fail "the full read lacks the per-account table"
  db_read "a totals-only read holds no account id" db-totals "$FILLED" --totals-only
  case "$DB_DOC" in *-totals.md) ;; *) fail "unexpected doc name $DB_DOC" ;; esac
  if grep -Eq '\| (9000|8000)[0-9][0-9] \|' "$DB_DOC"; then fail "the totals doc holds an id"; fi
  expect_line "$DB_DOC" "| 2026-11-03 | full | full | 4 | 4 | 2 | 1 | 1 |"
fi

# --- Result --------------------------------------------------------------------------------------

if [ "$FAILURES" -gt 0 ]; then
  echo "accounts-snapshot_test: $FAILURES failure(s)"
  exit 1
fi
echo "accounts-snapshot_test: all cases passed"
