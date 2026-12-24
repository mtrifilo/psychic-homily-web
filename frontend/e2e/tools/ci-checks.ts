/**
 * The checks CI runs beside the test suites, and the paths that can fail
 * each. tests-for-change.test.ts reads ci.yml and fails when a script it runs
 * is neither here nor in NOT_FOR_A_CHANGE.
 */
export interface CiCheck {
  why: string
  globs: readonly string[]
  command: string
}

const MIGRATIONS = ['backend/db/migrations/**']

export const CI_CHECKS: readonly CiCheck[] = [
  { why: 'migration order', globs: MIGRATIONS, command: 'bash scripts/check_migration_timestamps.sh origin/main' },
  { why: 'migration lock timeouts', globs: MIGRATIONS, command: 'bash scripts/check_migration_lock_timeout.sh origin/main' },
  {
    why: 'every up migration has a down',
    globs: MIGRATIONS,
    command: `(cd backend/db/migrations && for up in *.up.sql; do ls "\${up%.up.sql}.down.sql" > /dev/null || exit 1; done)`,
  },
  {
    why: 'column types the server asserts at boot',
    globs: [...MIGRATIONS, 'backend/db/*.go'],
    command: 'bash scripts/check_schema_assertion_types.sh origin/main',
  },
  {
    why: 'entity request payloads match the database',
    globs: [...MIGRATIONS, 'backend/**/entity_request_payloads.go'],
    command: 'bash scripts/check_entity_request_payloads.sh',
  },
  {
    why: 'generated API types are current',
    globs: ['backend/internal/api/**', 'backend/internal/services/contracts/**', 'backend/internal/models/**', 'backend/cmd/openapi-spec/**', 'frontend/types/api.d.ts', 'scripts/gen-api-types.sh'],
    command: '(cd frontend && bun run api:types:check)',
  },
  {
    why: 'generated mocks are current',
    globs: ['backend/internal/services/contracts/**', 'backend/internal/api/handlers/gen/**', 'backend/internal/api/handlers/shared/testhelpers/mocks_gen.go'],
    command: '(cd backend && go generate ./... && git diff --exit-code -- internal/api/handlers/shared/testhelpers/mocks_gen.go)',
  },
  {
    why: 'generated affiliate parameters are current',
    globs: ['frontend/lib/tickets/ticketVendors.ts', 'scripts/gen-affiliate-params.ts', 'backend/internal/services/admin/affiliate_params_gen.go'],
    command: '(cd frontend && bun run affiliate:params && git diff --exit-code -- ../backend/internal/services/admin/affiliate_params_gen.go)',
  },
  { why: 'the graph layout worker (use the Node version backend/Dockerfile pins)', globs: ['backend/layout/**', 'backend/Dockerfile'], command: '(cd backend/layout && npm ci && node --test)' },
  { why: 'one pinned Node version', globs: ['backend/Dockerfile'], command: 'bash scripts/check_node_base_pin.sh' },
  { why: 'the entrypoint hides the database password', globs: ['backend/docker-entrypoint.sh'], command: 'bash scripts/check_entrypoint_redaction_test.sh' },
  { why: 'shell lint', globs: ['**/*.sh', '.shellcheckrc'], command: 'bash scripts/check_shell.sh' },
  { why: 'the ph CLI', globs: ['cli/**'], command: '(cd cli && bun run typecheck && bun test < /dev/null)' },
]

/** Scripts ci.yml runs that test no change. A script's own self-test needs no entry. */
export const NOT_FOR_A_CHANGE: readonly string[] = ['scripts/e2e-retry-summary.mjs']
