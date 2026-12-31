#!/usr/bin/env bash
# scripts/compare-settings_test.sh
#
# Self-test for scripts/compare-settings.sh, with a stand-in `railway` that
# answers from files. Needs no network or credential, and touches nothing
# outside its own mktemp -d.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
FIXTURE="$(mktemp -d)"
trap 'rm -rf "$FIXTURE"' EXIT
mkdir "$FIXTURE/bin"

cat > "$FIXTURE/bin/railway" <<'STUB'
#!/usr/bin/env bash
# railway variables --json -s <service> -e <environment>
cat "$FIXTURE/$6.json"
STUB
chmod +x "$FIXTURE/bin/railway"
export FIXTURE

FAILURES=0
OUT=""
STATUS=0

run() { # <stage json> <production json>
  printf '%s' "$1" > "$FIXTURE/stage.json"
  printf '%s' "$2" > "$FIXTURE/production.json"
  OUT="$(PATH="$FIXTURE/bin:$PATH" bash "$SCRIPT_DIR/compare-settings.sh" 2>&1)"
  STATUS=$?
}
check() { # <case> <condition's status>
  if [ "$2" -eq 0 ]; then echo "ok   $1"; else
    echo "FAIL $1 (exit $STATUS)"; printf '%s\n' "$OUT" | sed 's/^/     /'
    FAILURES=$((FAILURES + 1))
  fi
}
exits() { [ "$STATUS" -eq "$1" ]; }
says() { grep -qF -- "$1" <<<"$OUT"; }

# The shapes of 2026-12-31, when PSY-3054 was found.
STAGE='{"FRONTEND_URL":"https://stage.site.test","WEBAUTHN_RP_ORIGINS":"https://stage.site.test",
"CORS_ALLOWED_ORIGINS":"https://stage.site.test,b.site.test,https://c.site.test,https://d.site.test,http://localhost:3000",
"DISABLE_RADIO_FETCH":"1","JWT_SECRET_KEY":"stage-secret","RAILWAY_SERVICE_ID":"x"}'
PRODUCTION='{"FRONTEND_URL":"https://www.site.test","WEBAUTHN_RP_ORIGINS":"https://site.test,https://www.site.test",
"CORS_ALLOWED_ORIGINS":"https://site.test, https://www.site.test,https://c.site.test,https://d.site.test,http://localhost:3000",
"RATE_LIMIT_TRUSTED_PROXY_HOPS":"2","SENTRY_READ_TOKEN":"read-secret","JWT_SECRET_KEY":"production-secret"}'

run "$STAGE" "$PRODUCTION"
exits 1 && says "FRONTEND_URL" && says "production: 1 web address: https www"
check "reports the www address of PSY-3054" $?
! says "WEBAUTHN" && ! says "CORS" && ! says "RADIO" && ! says "HOPS" && ! says "SENTRY" && ! says "RAILWAY_"
check "leaves out the known differences and Railway's own settings" $?
! says "secret" && ! says "site.test" && ! says "localhost"
check "prints no secret and no address" $?

run "$STAGE" "$(printf '%s' "$PRODUCTION" | sed 's|"FRONTEND_URL":"https://www\.|"FRONTEND_URL":"https://|')"
exits 0 && says "5 known"
check "passes once only known differences remain" $?

run '{"DISABLE_RADIO_FETCH":"0"}' '{"A":"x"}'
exits 1 && says "DISABLE_RADIO_FETCH" && says "switch 0"
check "reports a known setting again when its shape changes" $?

run '{"A":"","B":"8080","C":"https://a.test","D":"true","E":"same","F":"https://a.test"}' \
    '{"A":"hunter2","B":"hunter2,hunter3","C":"https://a.test:99/","D":"false","E":"other","F":"postgres://u:hunter2@h/db"}'
exits 1 && says "stage:      empty" && says "stage:      number" && says "https port trailing slash" &&
  says "production: switch false" && ! grep -qx E <<<"$OUT" && ! says "hunter" && ! says "8080" && ! says "99"
check "names each shape without its value" $?

run '{"A":"line one\nhunter2|x"}' '{"A":"1"}'
exits 1 && says "stage:      text" && ! says "hunter2"
check "keeps a value with line breaks to itself" $?

for answer in '' '{}' 'hunter2 not json' '["hunter2"]'; do
  run '{"A":"1"}' "$answer"
  exits 3 && ! says "hunter2"
  check "refuses an unreadable answer: '${answer:0:2}'" $?
done

if [ "$FAILURES" -gt 0 ]; then echo "$FAILURES case(s) failed" >&2; exit 1; fi
echo "all cases passed"
