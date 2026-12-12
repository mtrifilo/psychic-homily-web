import { describe, expect, it } from 'vitest'
import { fakeShell, type FakeRule } from './fakeShell'
import { liveBackend, stageServes } from './stageServes'

const MERGE = 'a'.repeat(40)
const LATER = 'b'.repeat(40)
const OLDER = 'c'.repeat(40)
const HOST = 'psychic-homily-abc-team.vercel.app'

function deployment(sha: string, status: string, createdAt: string) {
  return { status, createdAt, meta: { commitHash: sha, branch: 'main' } }
}

describe('liveBackend', () => {
  it('is the newest SUCCESS deployment, and reports a newer one still building', () => {
    const served = liveBackend([deployment(OLDER, 'REMOVED', '2026-12-12T10:00:00Z'), deployment(MERGE, 'SUCCESS', '2026-12-12T11:00:00Z'), deployment(LATER, 'BUILDING', '2026-12-12T12:00:00Z')])
    expect(served.sha).toBe(MERGE)
    expect(served.detail).toMatch(/newest deployment bbbbbbbbb is BUILDING/)
  })

  it('stays on the older deployment when the merge\'s build failed', () => {
    expect(liveBackend([deployment(OLDER, 'SUCCESS', '2026-12-12T10:00:00Z'), deployment(MERGE, 'FAILED', '2026-12-12T11:00:00Z')]).sha).toBe(OLDER)
  })

  it('has no commit when nothing is live', () => {
    expect(liveBackend([deployment(MERGE, 'FAILED', '2026-12-12T11:00:00Z')]).sha).toBeNull()
  })
})

function stage(o: { backend?: string; aliasHost?: string; target?: string; deployedHostFor?: Record<string, string> }): FakeRule[] {
  return [
    { match: 'railway deployment list -s passionate-art -e stage', reply: { stdout: JSON.stringify([deployment(o.backend ?? MERGE, 'SUCCESS', '2026-12-12T11:00:00Z')]) } },
    { match: 'vercel inspect stage.psychichomily.com --json', reply: { stdout: JSON.stringify({ url: o.aliasHost ?? HOST, readyState: 'READY', target: o.target ?? 'preview' }) } },
    {
      match: /^gh api repos\/o\/r\/deployments\?sha=/,
      reply: line => {
        const sha = /sha=([0-9a-f]+)/.exec(line)![1]
        return { stdout: JSON.stringify(o.deployedHostFor?.[sha] ? [{ id: sha.charCodeAt(0), sha, environment: 'Preview', creator: { login: 'vercel[bot]' } }] : []) }
      },
    },
    {
      match: /^gh api repos\/o\/r\/deployments\/\d+\/statuses/,
      reply: line => {
        const id = Number(/deployments\/(\d+)\//.exec(line)![1])
        const sha = String.fromCharCode(id).repeat(40)
        return { stdout: JSON.stringify([{ state: 'success', environment_url: `https://${o.deployedHostFor![sha]}` }]) }
      },
    },
  ]
}

const base = { repoRoot: '/r', backendDir: '/r/backend', repo: 'o/r', candidates: [LATER, MERGE] }

describe('stageServes', () => {
  it('is ready when the backend serves a descendant and the alias serves a candidate', () => {
    const w = stageServes(fakeShell(stage({ backend: LATER, deployedHostFor: { [LATER]: HOST } })), { ...base, needBackend: true, needFrontend: true })
    expect(w.ready).toBe(true)
    expect(w.frontend?.sha).toBe(LATER)
  })

  it('is not ready while the backend serves an older commit, including a redeploy of one', () => {
    const w = stageServes(fakeShell(stage({ backend: OLDER })), { ...base, needBackend: true, needFrontend: false })
    expect(w.ready).toBe(false)
    expect(w.frontend).toBeNull()
  })

  it('is not ready while the backend serves a commit off main\'s line, such as a branch made after the merge', () => {
    expect(stageServes(fakeShell(stage({ backend: 'd'.repeat(40) })), { ...base, needBackend: true, needFrontend: false }).ready).toBe(false)
  })

  it('is not ready while the alias serves a deployment of none of the candidates', () => {
    const w = stageServes(fakeShell(stage({ deployedHostFor: { [MERGE]: 'some-other-host.vercel.app' } })), { ...base, needBackend: false, needFrontend: true })
    expect(w.ready).toBe(false)
    expect(w.frontend?.detail).toMatch(/none of the 2 commit/)
  })

  it('ignores deployments GitHub records from anything but Vercel', () => {
    const rules = stage({ deployedHostFor: { [MERGE]: HOST } })
    // Ahead of the default rule for the same call, so this answer wins.
    rules.unshift({ match: /^gh api repos\/o\/r\/deployments\?sha=/, reply: { stdout: JSON.stringify([{ id: 97, sha: MERGE, environment: 'Preview', creator: { login: 'someone' } }]) } })
    expect(stageServes(fakeShell(rules), { ...base, needBackend: false, needFrontend: true }).ready).toBe(false)
  })

  it('refuses when the alias resolves to a production deployment', () => {
    expect(() => stageServes(fakeShell(stage({ target: 'production' })), { ...base, needBackend: false, needFrontend: true })).toThrow(/production/)
  })

  it('waits for neither side when the pull request changed neither', () => {
    const shell = fakeShell([])
    expect(stageServes(shell, { ...base, needBackend: false, needFrontend: false }).ready).toBe(true)
    expect(shell.calls).toEqual([])
  })
})
