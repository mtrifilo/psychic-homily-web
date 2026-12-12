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
# environment and the Postgres service, refuses another environment, and
# records the project; that the URL, user and password (percent-encoded and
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
# Runs in CI (Migration Lint) and locally:
#   bash scripts/accounts-snapshot_test.sh
#
# Needs bash, python3 and git. It touches nothing outside its own mktemp -d and
# needs no network and no database.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
UNDER_TEST="$SCRIPT_DIR/accounts-snapshot.sh"

TMP="$(mktemp -d)" || exit 1
trap 'rm -rf "$TMP"' EXIT

REAL_DATE="$(command -v date)" || { echo "date is required"; exit 1; }
REAL_AWK="$(command -v awk)" || { echo "awk is required"; exit 1; }
REAL_GIT="$(command -v git)" || { echo "git is required"; exit 1; }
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

CASE="the doc holds the six tables rendered from psql's results"
expect_line "$DOC" "# Accounts snapshot $READ_DATE"
expect_line "$DOC" "- Read at: ${READ_DATE}T10:20:30Z (UTC)"
expect_line "$DOC" '- Target: the database named by the environment variable `FIXTURE_DB_URL`'
for heading in "## 1. Totals" "## 2. Non-admin accounts created per month" \
  "## 3. The 3 most recently created non-admin accounts" \
  "## 4. Non-admin marks per month, by action and entity type" \
  "## 5. Non-admin accounts with any mark, per month" \
  "## 6. Admin accounts' marks by action (scale only)"; do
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

# --- The SQL fed to psql ----------------------------------------------------------------

CASE="the SQL is SELECT statements only and selects no personal column"
run --database-url-env FIXTURE_DB_URL --out "$TMP/sql-out"
expect_status 0
python3 - "$STUB_LOG_DIR/psql.stdin" <<'PY' || fail "the SQL check failed (see above)"
import re, sys
lines = open(sys.argv[1]).read().splitlines()
problems = []
meta = [line for line in lines if line.startswith("\\")]
if [line.split()[0] for line in meta] != ["\\o"] * 6:
    problems.append("expected six \\o lines and no other meta-command, got %r" % meta)
sql = "\n".join(line for line in lines if not line.startswith("\\"))
statements = [s.strip() for s in sql.split(";") if s.strip()]
if len(statements) != 6:
    problems.append("expected 6 statements, got %d" % len(statements))
for statement in statements:
    if not re.match(r"SELECT\b", statement):
        problems.append("a statement does not start with SELECT: %.40r" % statement)
if not re.search(r"ORDER BY created_at DESC, id DESC\s+LIMIT 50\b", sql):
    problems.append("the recent-accounts query no longer lists the 50 newest accounts")
if "count(*) FILTER (WHERE NOT is_admin AND email_verified) AS non_admin_verified" not in sql:
    problems.append("non_admin_verified no longer counts every verified non-admin account")
if re.search(r"(?<!count\()\*", sql):
    problems.append("the SQL selects * somewhere other than count(*)")
# email is read once, inside the plus-address count.
plus_count = "count(*) FILTER (WHERE NOT is_admin AND email LIKE '%+%') AS non_admin_plus_address"
if sql.count(plus_count) != 1:
    problems.append("the plus-address count is missing or changed")
# An allowlist, so it fails closed: outside string literals, every identifier
# must be one of these keywords, functions, tables, aliases and columns. A
# column added to a query, personal or not, fails here until it is added
# deliberately, and so does any keyword that writes.
code = re.sub(r"'[^']*'", "''", sql.replace(plus_count, "count(*) AS non_admin_plus_address"))
allowed = set("""
select from where and or not is null as filter distinct group by order desc limit
join left on case when then else end in count min max to_char date_trunc date
users user_bookmarks u b
id user_id created_at is_admin deleted_at email_verified is_active action entity_type
all_rows admin non_admin non_admin_not_deleted non_admin_verified
non_admin_plus_address month created verified deleted active show_saves follows
other_marks days_with_a_mark first_mark last_mark marks accounts accounts_with_a_mark
""".split())
for word in sorted(set(re.findall(r"[a-z_][a-z0-9_]*", code.lower())) - allowed):
    problems.append("the SQL names %s, which is not on the allowlist" % word)
# Admin accounts: each \o file's statement must filter as its section says.
# totals splits admin and non-admin in its FILTERs, so every non-admin column
# carries NOT is_admin; the next four exclude admins in a WHERE; the last
# reads admins only.
sections = [line.split()[1].rsplit(".", 1)[0] for line in meta]
rules = {
    "totals": lambda st: len(re.findall(r"FILTER \(WHERE NOT is_admin\b", st)) == 4,
    "created_per_month": lambda st: re.search(r"\bWHERE NOT is_admin\b", st),
    "recent_accounts": lambda st: re.search(r"\bWHERE NOT is_admin\b", st),
    "marks_per_month": lambda st: re.search(r"\bWHERE NOT u\.is_admin\b", st),
    "active_per_month": lambda st: re.search(r"\bWHERE NOT u\.is_admin\b", st),
    "admin_marks": lambda st: re.search(r"\bWHERE u\.is_admin\b", st) and "NOT u.is_admin" not in st,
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

# --- Result --------------------------------------------------------------------------------------

if [ "$FAILURES" -gt 0 ]; then
  echo "accounts-snapshot_test: $FAILURES failure(s)"
  exit 1
fi
echo "accounts-snapshot_test: all cases passed"
