import { execFile } from 'node:child_process'
import { createHmac } from 'node:crypto'
import { chmodSync, mkdtempSync, readFileSync, rmSync, statSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { promisify } from 'node:util'
import { BYPASS_ENV } from './bypass'
import type { Redactor } from './redact'
import { Refusal } from './refusal'
import type { Role } from './steps'
import { STAGE_ORIGIN, type Target } from './targets'

const run = promisify(execFile)

export type SignedInRole = Exclude<Role, 'visitor'>

/**
 * What the signed-in profile must report for each role, and whether a command
 * makes the account. It mirrors the role table in
 * backend/internal/stageguard/accounts.go (a test compares them),
 * which refuses to mint for an account in any other state; checking the
 * profile as well catches an account that changed after its link was minted.
 */
export const ROLE_ACCOUNTS: Record<SignedInRole, { admin: boolean; emailVerified: boolean; creatable: boolean }> = {
  user: { admin: false, emailVerified: true, creatable: false },
  admin: { admin: true, emailVerified: true, creatable: false },
  user2: { admin: false, emailVerified: true, creatable: true },
  unverified: { admin: false, emailVerified: false, creatable: true },
}

/**
 * Writes a stage sign-in link for role to outFile (an absolute path). The
 * signal stops it when the command's deadline passes, so no link is minted
 * for a run that is already over.
 */
export type Minter = (role: SignedInRole, outFile: string, signal?: AbortSignal) => Promise<void>

export type Exec = (
  file: string,
  args: string[],
  options: { cwd: string; env: NodeJS.ProcessEnv; timeout: number; maxBuffer: number; signal?: AbortSignal }
) => Promise<unknown>

/**
 * The stage minter: backend/cmd/stage-sign-in-link, run from backendDir (a
 * checkout whose backend matches the commit on stage, where the Railway CLI is
 * linked). The child gets no bypass secret, and its output is shown only on
 * failure, redacted.
 */
export function goMinter(backendDir: string, redactor: Redactor, exec: Exec = run): Minter {
  return async (role, outFile, signal) => {
    const env = { ...process.env }
    delete env[BYPASS_ENV]
    try {
      await exec('go', ['run', './cmd/stage-sign-in-link', '--role', role, '--out', outFile], {
        cwd: backendDir,
        env,
        timeout: 240_000,
        maxBuffer: 1 << 20,
        signal,
      })
    } catch (err) {
      const e = err as { stderr?: string; message?: string }
      const tail = (e.stderr || e.message || '').trim().split('\n').slice(-5).join('\n')
      throw new Refusal(`the stage sign-in command failed in ${backendDir}:\n${redactor.text(tail)}`)
    }
  }
}

/**
 * Mints a stage link into a private scratch directory, reads it and deletes
 * the directory before returning, whatever happens. The link and its token are
 * registered with the redactor before the caller can use them. An error never
 * includes the file's content.
 */
export async function stageSignInLink(role: SignedInRole, mint: Minter, redactor: Redactor, signal?: AbortSignal): Promise<string> {
  const dir = mkdtempSync(join(tmpdir(), 'stage-verify-'))
  let text: string
  try {
    chmodSync(dir, 0o700)
    const file = join(dir, 'link')
    await mint(role, file, signal)
    if ((statSync(file).mode & 0o077) !== 0) throw new Refusal('the sign-in link file is readable by others; refusing to use it')
    text = readFileSync(file, 'utf8').trim()
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
  redactor.addSecret(text)
  let url: URL
  try {
    url = new URL(text)
  } catch {
    throw new Refusal('the sign-in command wrote something that is not a URL')
  }
  const token = url.searchParams.get('token') ?? ''
  redactor.addSecret(token)
  if (url.origin !== STAGE_ORIGIN || url.pathname !== '/auth/magic-link' || !token) {
    throw new Refusal('the sign-in command wrote a link that is not a stage sign-in link')
  }
  return url.toString()
}

/**
 * Signing secret of the dispatch stack's backend. It must equal
 * JWT_SECRET_KEY in scripts/dispatch/stack-up.sh (a test reads that file); it
 * is a fixed test value, not a secret.
 */
export const DISPATCH_JWT_SECRET = 'dispatch-jwt-secret-key-for-testing-only'

/**
 * The seeded accounts of a dispatch stack (frontend/e2e/setup-db.sh), each in
 * its role's ROLE_ACCOUNTS state.
 */
export const LOCAL_ACCOUNTS: Record<SignedInRole, string> = {
  user: 'e2e-user@test.local',
  admin: 'e2e-admin@test.local',
  user2: 'e2e-user-1@test.local',
  unverified: 'e2e-unverified@test.local',
}

type UserIdLookup = (postgresUrl: string, email: string) => Promise<number>

const psqlUserId: UserIdLookup = async (postgresUrl, email) => {
  try {
    // email is one of the LOCAL_ACCOUNTS constants above, never input.
    const { stdout } = await run('psql', [postgresUrl, '-tAc', `SELECT id FROM users WHERE email = '${email}'`], { timeout: 20_000 })
    return Number.parseInt(stdout.trim(), 10)
  } catch {
    // The underlying error quotes the command line, database URL included.
    throw new Refusal('could not read the local stack database with psql; is psql installed and the stack up?')
  }
}

/** A sign-in link for a local isolated stack, signed with its known secret. */
export async function localSignInLink(
  role: SignedInRole,
  target: Target,
  redactor: Redactor,
  lookup: UserIdLookup = psqlUserId
): Promise<string> {
  if (target.name !== 'local' || !target.postgresUrl) {
    throw new Refusal('signing in locally needs an isolated dispatch stack (stack-up.sh --mode=isolated)')
  }
  redactor.addSecret(target.postgresUrl)
  const email = LOCAL_ACCOUNTS[role]
  const userId = await lookup(target.postgresUrl, email)
  if (!Number.isInteger(userId) || userId <= 0) throw new Refusal(`the local stack has no ${role} test account`)
  const now = Math.floor(Date.now() / 1000)
  const token = signHS256(
    { user_id: userId, email, iss: 'psychic-homily-backend', sub: 'magic-link', iat: now, exp: now + 15 * 60 },
    DISPATCH_JWT_SECRET
  )
  redactor.addSecret(token)
  return `${target.origin}/auth/magic-link?token=${encodeURIComponent(token)}`
}

/**
 * An HS256 JWT with the claims the backend's magic-link check reads (the
 * shape of frontend/e2e/helpers/jwt.ts createMagicLinkToken).
 */
function signHS256(claims: Record<string, unknown>, secret: string): string {
  const encode = (value: unknown) => Buffer.from(JSON.stringify(value)).toString('base64url')
  const body = `${encode({ alg: 'HS256', typ: 'JWT' })}.${encode(claims)}`
  return `${body}.${createHmac('sha256', secret).update(body).digest('base64url')}`
}
