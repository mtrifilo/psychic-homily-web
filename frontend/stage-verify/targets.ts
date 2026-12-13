import { readFileSync } from 'node:fs'
import { isAbsolute, join } from 'node:path'
import { Refusal } from './refusal'

/**
 * The only places the driver may open: stage, or a local dispatch stack.
 * Production is refused by construction (no target names it) and again at
 * every navigation (resolvePath) and every request (isProductionHost).
 */
type TargetName = 'stage' | 'local'

export interface Target {
  name: TargetName
  /** The frontend origin every path is resolved against. */
  origin: string
  /** The API base the frontend calls; read once after sign-in to confirm the role. */
  apiBase: string
  /** A local isolated stack's database, used only to look up test user ids. */
  postgresUrl?: string
  /** Whether the signed-in roles can sign in on this target. */
  signInAvailable: boolean
}

export const STAGE_ORIGIN = 'https://stage.psychichomily.com'
const STAGE_API_ORIGIN = 'https://stage.api.psychichomily.com'

export const STAGE_HOSTS: ReadonlySet<string> = new Set([new URL(STAGE_ORIGIN).hostname, new URL(STAGE_API_ORIGIN).hostname])
export const PRODUCTION_DOMAIN = 'psychichomily.com'
const LOOPBACK_HOSTS = new Set(['localhost', '127.0.0.1', '[::1]'])

function normalizeHost(host: string): string {
  return host.toLowerCase().replace(/\.$/, '')
}

/**
 * True for every host of the product's domain except the two stage hosts.
 * An unknown subdomain counts as production: refusing too much fails closed.
 * Every browser context aborts requests to these hosts.
 */
export function isProductionHost(host: string): boolean {
  const h = normalizeHost(host)
  if (STAGE_HOSTS.has(h)) return false
  return h === PRODUCTION_DOMAIN || h.endsWith('.' + PRODUCTION_DOMAIN)
}

/** Parses the KEY=VALUE lines stack-up.sh writes; quotes are stripped. */
export function parseDotEnv(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const line of text.split('\n')) {
    const m = /^\s*([A-Z0-9_]+)=(.*)$/.exec(line)
    if (!m) continue
    out[m[1]] = m[2].trim().replace(/^"(.*)"$/, '$1')
  }
  return out
}

/** Parses a URL from the stack's .env and refuses it unless it is on localhost. */
function loopbackUrl(raw: string | undefined, what: string, protocols: readonly string[]): URL {
  let url: URL
  try {
    url = new URL(raw ?? '')
  } catch {
    throw new Refusal(`${what} is missing or not a URL in the dispatch stack's .env`)
  }
  if (!protocols.includes(url.protocol) || !LOOPBACK_HOSTS.has(url.hostname)) {
    throw new Refusal(`${what} must be a ${protocols.join(' or ')} URL on localhost, got host ${url.hostname}`)
  }
  return url
}

/**
 * A local target is a dispatch stack started by scripts/dispatch/stack-up.sh
 * in `worktree`. Only an isolated stack can sign in, because only there does
 * the driver know the backend's signing secret and own the database.
 */
export function localTarget(worktree: string, read: (path: string) => string = p => readFileSync(p, 'utf8')): Target {
  if (!isAbsolute(worktree)) throw new Refusal(`--worktree must be an absolute path, got ${worktree}`)
  let text: string
  try {
    text = read(join(worktree, 'dispatch-stack', '.env'))
  } catch {
    throw new Refusal(`no dispatch stack in ${worktree}: start one with scripts/dispatch/stack-up.sh`)
  }
  const env = parseDotEnv(text)
  const mode = env.STACK_MODE
  if (mode !== 'isolated' && mode !== 'shared') {
    throw new Refusal(`the dispatch stack in ${worktree} has mode ${mode ?? 'unknown'}; it needs a frontend (isolated or shared)`)
  }
  const origin = loopbackUrl(env.STACK_FRONTEND_URL, 'STACK_FRONTEND_URL', ['http:']).origin
  let postgresUrl: string | undefined
  if (mode === 'isolated' && env.STACK_POSTGRES_URL) {
    loopbackUrl(env.STACK_POSTGRES_URL, 'STACK_POSTGRES_URL', ['postgres:', 'postgresql:'])
    postgresUrl = env.STACK_POSTGRES_URL
  }
  // A dispatch stack's frontend proxies the API at /api (stack-up.sh sets
  // NEXT_PUBLIC_API_URL to it), so the session cookie and the API share a host.
  return { name: 'local', origin, apiBase: `${origin}/api`, postgresUrl, signInAvailable: postgresUrl !== undefined }
}

export function resolveTarget(name: string, worktree: string): Target {
  if (name === 'stage') {
    return { name: 'stage', origin: STAGE_ORIGIN, apiBase: STAGE_API_ORIGIN, signInAvailable: true }
  }
  if (name === 'local') return localTarget(worktree)
  throw new Refusal(`--target must be stage or local, got ${JSON.stringify(name)}; production is never a target`)
}

/**
 * Why a step's path is not a site path, or null. "//host/x" and "/\host/x"
 * both parse to another host. The step schema and resolvePath apply this one
 * rule.
 */
export function sitePathProblem(path: string): string | null {
  if (!path.startsWith('/') || path.startsWith('//') || path.includes('\\')) {
    return `a path must start with a single "/" and contain no backslash, got ${JSON.stringify(path)}`
  }
  return null
}

/**
 * Resolves a step's path against the target; whatever the URL parser makes of
 * it must stay on the target's origin.
 */
export function resolvePath(target: Target, path: string): string {
  const problem = sitePathProblem(path)
  if (problem) throw new Refusal(problem)
  const url = new URL(path, target.origin)
  if (url.origin !== target.origin) {
    throw new Refusal(`path ${JSON.stringify(path)} leaves the target origin`)
  }
  return url.toString()
}
