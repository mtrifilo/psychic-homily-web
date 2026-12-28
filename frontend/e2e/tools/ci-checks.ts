/**
 * The checks CI runs beside the test suites, and the paths that can fail
 * each. tests-for-change.test.ts reads ci.yml and fails when a script it runs
 * is neither here nor in NOT_FOR_A_CHANGE.
 */
export interface CiCheck {
  why: string
  globs: readonly string[]
  /** The scripts CI runs for it. */
  scripts?: readonly string[]
}

const MIGRATIONS = ['backend/db/migrations/**']

export const CI_CHECKS: readonly CiCheck[] = [
  { why: 'migration order', globs: MIGRATIONS, scripts: ['scripts/check_migration_timestamps.sh'] },
  { why: 'migration lock timeouts', globs: MIGRATIONS, scripts: ['scripts/check_migration_lock_timeout.sh'] },
  {
    why: 'every up migration has a down',
    globs: MIGRATIONS,
  },
  {
    why: 'column types the server asserts at boot',
    globs: [...MIGRATIONS, 'backend/db/*.go'],
    scripts: ['scripts/check_schema_assertion_types.sh'],
  },
  {
    why: 'entity request payloads match the database',
    globs: [...MIGRATIONS, 'backend/**/entity_request_payloads.go'],
    scripts: ['scripts/check_entity_request_payloads.sh'],
  },
  {
    why: 'generated API types are current',
    globs: ['backend/internal/api/**', 'backend/internal/services/contracts/**', 'backend/internal/models/**', 'backend/cmd/openapi-spec/**', 'frontend/types/api.d.ts', 'scripts/gen-api-types.sh'],
  },
  {
    why: 'generated mocks are current',
    globs: ['backend/internal/services/contracts/**', 'backend/internal/api/handlers/gen/**', 'backend/internal/api/handlers/shared/testhelpers/mocks_gen.go'],
  },
  {
    why: 'generated affiliate parameters are current',
    globs: ['frontend/lib/tickets/ticketVendors.ts', 'scripts/gen-affiliate-params.ts', 'backend/internal/services/admin/affiliate_params_gen.go'],
  },
  { why: 'the graph layout worker (use the Node version backend/Dockerfile pins)', globs: ['backend/layout/**', 'backend/Dockerfile'] },
  { why: 'one pinned Node version', globs: ['backend/Dockerfile'], scripts: ['scripts/check_node_base_pin.sh'] },
  { why: 'the entrypoint hides the database password', globs: ['backend/docker-entrypoint.sh'], scripts: ['scripts/check_entrypoint_redaction_test.sh'] },
  { why: 'shell lint', globs: ['**/*.sh', '.shellcheckrc'], scripts: ['scripts/check_shell.sh'] },
  { why: 'the ph CLI', globs: ['cli/**'] },
]

/** Scripts ci.yml runs that test no change. A script's own self-test needs no entry. */
export const NOT_FOR_A_CHANGE: readonly string[] = ['scripts/e2e-retry-summary.mjs', 'scripts/run_self_tests.sh']
