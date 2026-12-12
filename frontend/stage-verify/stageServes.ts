import { Refusal } from './refusal'
import { isAncestor } from './repo'
import { must, type Shell } from './shell'
import { STAGE_ORIGIN } from './targets'

/**
 * Which main commit stage is serving, read from the two hosts that serve it.
 * Stage counts as serving a merge when what it serves IS that merge or a later
 * commit on main; a redeploy of an older commit therefore does not count.
 *
 * Backend: Railway's stage environment keeps one live deployment of the
 * backend service, the newest with status SUCCESS; its metadata carries the
 * commit. A build that failed leaves the older deployment live.
 *
 * Frontend: stage.psychichomily.com is a Vercel alias that moves to each READY
 * deployment of main. `vercel inspect` on the alias names the deployment's
 * own host but not its commit, so the commit comes from GitHub: Vercel records
 * every deployment it builds as a GitHub deployment of that commit
 * (environment Preview), whose status carries the same host.
 *
 * Only stage names appear here; nothing reads production.
 */
export const STAGE_BACKEND_SERVICE = 'passionate-art'
export const STAGE_ENVIRONMENT = 'stage'
export const STAGE_FRONTEND_HOST = new URL(STAGE_ORIGIN).hostname

export interface Served {
  /** The commit served, when it could be read. */
  sha: string | null
  /** One line about what was seen, safe to print. */
  detail: string
}

interface RailwayDeployment {
  status: string
  createdAt: string
  meta?: { commitHash?: string; branch?: string }
}

/** The commit of stage's live backend deployment. */
export function servedBackend(shell: Shell, backendDir: string): Served {
  const raw = must(shell, 'railway', ['deployment', 'list', '-s', STAGE_BACKEND_SERVICE, '-e', STAGE_ENVIRONMENT, '--limit', '20', '--json'], { cwd: backendDir })
  return liveBackend(JSON.parse(raw) as RailwayDeployment[])
}

/** The newest SUCCESS deployment is the live one; the newest of any status is reported too. */
export function liveBackend(deployments: RailwayDeployment[]): Served {
  const byNewest = [...deployments].sort((a, b) => b.createdAt.localeCompare(a.createdAt))
  const live = byNewest.find(d => d.status === 'SUCCESS')
  const newest = byNewest[0]
  const short = (d?: RailwayDeployment) => d?.meta?.commitHash?.slice(0, 9) ?? 'unknown'
  const pending = newest && newest !== live ? `; newest deployment ${short(newest)} is ${newest.status}` : ''
  if (!live?.meta?.commitHash) return { sha: null, detail: `backend: no live deployment found${pending}` }
  return { sha: live.meta.commitHash, detail: `backend serves ${short(live)}${pending}` }
}

interface GithubDeployment {
  id: number
  sha: string
  environment: string
  creator?: { login?: string }
}

/**
 * The commit behind the deployment the stage alias points at, looked up among
 * the candidate commits (newest first). Null when the alias serves none of
 * them, which is the case while the merge is still building.
 */
export function servedFrontend(shell: Shell, cwd: string, repo: string, candidates: readonly string[]): Served {
  const inspected = JSON.parse(must(shell, 'vercel', ['inspect', STAGE_FRONTEND_HOST, '--json'], { cwd })) as { url?: string; readyState?: string; target?: string }
  if (!inspected.url) return { sha: null, detail: 'frontend: vercel inspect named no deployment' }
  if (inspected.target === 'production') throw new Refusal(`${STAGE_FRONTEND_HOST} resolved to a production deployment; refusing`)
  const host = inspected.url
  for (const sha of candidates) {
    const deployments = JSON.parse(
      must(shell, 'gh', ['api', `repos/${repo}/deployments?sha=${sha}&environment=Preview&per_page=20`], { cwd })
    ) as GithubDeployment[]
    for (const d of deployments.filter(d => d.creator?.login === 'vercel[bot]')) {
      const statuses = JSON.parse(must(shell, 'gh', ['api', `repos/${repo}/deployments/${d.id}/statuses?per_page=20`], { cwd })) as { state: string; environment_url?: string }[]
      if (statuses.some(s => s.state === 'success' && hostOf(s.environment_url) === host)) {
        return { sha, detail: `frontend serves ${sha.slice(0, 9)} (${inspected.readyState ?? 'state unknown'})` }
      }
    }
  }
  return { sha: null, detail: `frontend serves a deployment of none of the ${candidates.length} commit(s) from the merge to main's tip (${inspected.readyState ?? 'state unknown'})` }
}

function hostOf(url: string | undefined): string | null {
  if (!url) return null
  try {
    return new URL(url).host
  } catch {
    return null
  }
}

export interface StageWait {
  backend: Served | null
  frontend: Served | null
  ready: boolean
}

/**
 * One look at stage: is the merge served by each side the pull request
 * changed? A side the pull request did not change is not waited for.
 */
export function stageServes(
  shell: Shell,
  o: { repoRoot: string; backendDir: string; repo: string; merge: string; candidates: readonly string[]; needBackend: boolean; needFrontend: boolean }
): StageWait {
  let backend: Served | null = null
  let frontend: Served | null = null
  let ready = true
  if (o.needBackend) {
    backend = servedBackend(shell, o.backendDir)
    const ok = backend.sha !== null && servesMerge(shell, o.merge, backend.sha, o.repoRoot)
    if (!ok) ready = false
  }
  if (o.needFrontend) {
    frontend = servedFrontend(shell, o.repoRoot, o.repo, o.candidates)
    if (frontend.sha === null) ready = false
  }
  return { backend, frontend, ready }
}

function servesMerge(shell: Shell, merge: string, served: string, cwd: string): boolean {
  try {
    return isAncestor(shell, merge, served, cwd)
  } catch {
    // The served commit is not in this clone yet: it is newer than the last
    // fetch, so the next look (after a fetch) decides.
    return false
  }
}
