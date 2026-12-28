import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { loadEntries } from './entry'
import { fakeShell, type FakeRule } from './fakeShell'
import { STOP_GRACE_MS } from './entryProcess'
import { postMerge, type PostMergeDeps } from './postMerge'
import { releaseTag, renderComment, type RunRecord } from './postMergeComment'
import { STAGE_CHECK_HEADING } from './repo'
import { TEST_PLACE_LABEL } from './testLocation'

const MERGE = 'a'.repeat(40)
const HOST = 'psychic-homily-abc-team.vercel.app'
const SEED_LINE = 'result scenario=venue-alert instance=z9 dry_run=false venue_id=9 venue_slug=psy-stage-test-venue-z9-tucson-az day=2026-12-12 listed=1,2'

const BATCH = 'b'.repeat(40)
const BASE = 'c'.repeat(40)
const PR_TIP = 'd'.repeat(40)
const BATCH_TIP = 'e'.repeat(40)

function rules(o: { changed: string[]; servedAfter?: number; seedFails?: boolean; headHasMerge?: boolean; pollErrors?: number; pollGarbage?: number; inBatch?: boolean }): FakeRule[] {
  const onMain = o.inBatch ? BATCH : MERGE
  let errorsLeft = o.pollErrors ?? 0
  let garbageLeft = o.pollGarbage ?? 0
  let looks = 0
  return [
    {
      match: 'gh pr view 7 --json number,title',
      reply: { stdout: JSON.stringify({ number: 7, title: 'PSY-1: a change', url: 'https://github.com/o/r/pull/7', state: 'MERGED', headRefName: 'PSY-1/x', mergeCommit: { oid: MERGE }, mergedAt: '2026-12-12T10:00:00Z' }) },
    },
    { match: 'git fetch', reply: {} },
    { match: 'git cat-file', reply: {} },
    { match: 'git rev-parse HEAD', reply: { stdout: `${'f'.repeat(40)}\n` } },
    { match: 'git merge-base --is-ancestor', reply: { code: o.headHasMerge === false ? 1 : 0 } },
    { match: 'git diff --no-renames --name-only', reply: { stdout: o.changed.join('\n') } },
    { match: 'gh repo view', reply: { stdout: 'o/r\n' } },
    { match: 'git rev-list --first-parent', reply: { stdout: `${onMain}\n` } },
    { match: `git rev-list --ancestry-path ${MERGE}..origin/main`, reply: { stdout: `${BATCH}\n${BATCH_TIP}\n` } },
    { match: `git log --first-parent --format=%H%x09%P%x09%s --max-count=1 ${MERGE}`, reply: { stdout: `${MERGE}\t${BASE} ${PR_TIP}\tMerge pull request #7 from o/x\n` } },
    { match: `git log --first-parent --format=%H%x09%P%x09%s --max-count=1 ${BATCH}`, reply: { stdout: `${BATCH}\t${BASE} ${BATCH_TIP}\tMerge pull request #20 from o/nightly\n` } },
    { match: `git log --first-parent --format=%H%x09%P%x09%s ${BASE}..${BATCH_TIP}`, reply: { stdout: `${BATCH_TIP}\t${MERGE} ${PR_TIP}\tMerge pull request #8 from o/y\n${MERGE}\t${BASE} ${PR_TIP}\tMerge pull request #7 from o/x\n` } },
    {
      match: 'vercel inspect',
      reply: () => {
        if (errorsLeft > 0) {
          errorsLeft--
          return { code: 1, stderr: 'network blip' }
        }
        if (garbageLeft > 0) {
          garbageLeft--
          return { stdout: 'Please log in again.' }
        }
        looks++
        const served = looks > (o.servedAfter ?? 0)
        return { stdout: JSON.stringify({ url: served ? HOST : 'older.vercel.app', readyState: 'READY', target: 'preview' }) }
      },
    },
    { match: `gh api repos/o/r/deployments?sha=${onMain}`, reply: { stdout: JSON.stringify([{ id: 1, sha: onMain, environment: 'Preview', creator: { login: 'vercel[bot]' } }]) } },
    { match: /^gh api repos\/o\/r\/deployments\/1\/statuses/, reply: { stdout: JSON.stringify([{ state: 'success', environment_url: `https://${HOST}` }]) } },
    { match: 'go run ./cmd/stage-seed venue-alert', reply: o.seedFails ? { code: 1, stderr: 'refused' } : { stdout: `plan...\n${SEED_LINE}\n50 changes written.\n` } },
    { match: 'go run ./cmd/stage-seed clean', reply: { stdout: 'cleaned' } },
  ]
}

function passingRun(role: RunRecord['role'], phase: string, theme: RunRecord['theme'], viewport: RunRecord['viewport'], shot: string): RunRecord {
  return { role, phase, theme, viewport, pass: true, screenshots: [`${role}-${phase}-${theme}-${viewport}-${shot}.png`, `${role}-${phase}-${theme}-${viewport}-end.png`], steps: [], invariants: [], strayPlace: false, error: null }
}

describe('postMerge', () => {
  let out: string
  let logs: string[]
  let ran: { name: string; seed: string | null }[]
  let sleeps: number
  beforeEach(() => {
    out = mkdtempSync(join(tmpdir(), 'post-merge-'))
    logs = []
    ran = []
    sleeps = 0
  })
  afterEach(() => rmSync(out, { recursive: true, force: true }))

  const deps = (shell: ReturnType<typeof fakeShell>, clock = { t: 0 }): PostMergeDeps => ({
    shell,
    repoRoot: '/r',
    backendDir: '/r/backend',
    log: (l: string) => void logs.push(l),
    sleep: async (ms: number) => {
      sleeps++
      clock.t += ms
    },
    now: () => new Date(Date.UTC(2026, 11, 12) + clock.t),
    entryTimeoutMs: 60_000,
    lockDir: out,
    runEntry: async (name, dir, seed) => {
      ran.push({ name, seed })
      mkdirSync(dir, { recursive: true })
      const runs = [passingRun('visitor', 'checks', 'light', 1440, 'page'), passingRun('visitor', 'checks', 'dark', 1440, 'page')]
      for (const r of runs) for (const s of r.screenshots) writeFileSync(join(dir, s), 'png')
      writeFileSync(join(dir, 'facts.json'), JSON.stringify({ testLocation: TEST_PLACE_LABEL, runs }))
      return 0
    },
  })

  const options = { pr: 7, instance: 'z9', waitMinutes: 10, pollSeconds: 30, keepSeed: false }

  it('stops at once for a change that is not user-facing', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.test.ts', 'docs/x.md'] }))
    const r = await postMerge({ ...options, outDir: out }, deps(shell))
    expect(r).toEqual({ exit: 0, comment: null })
    expect(shell.calls.some(c => c.startsWith('vercel') || c.startsWith('go '))).toBe(false)
  })

  it('waits for stage, seeds once, runs every covering entry with the seed line, cleans its own instance and writes the comment', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'], servedAfter: 1 }))
    const r = await postMerge({ ...options, outDir: out }, deps(shell))
    expect(r.exit).toBe(0)
    expect(sleeps).toBe(1)
    expect(shell.calls.filter(c => c.startsWith('go run ./cmd/stage-seed venue-alert --instance z9 --confirm'))).toHaveLength(1)
    expect(ran.map(x => x.name)).toEqual(['venues.alert-arrival', 'venues.venue-page'])
    expect(ran.find(x => x.name === 'venues.alert-arrival')?.seed).toBe(SEED_LINE)
    expect(ran.find(x => x.name === 'venues.venue-page')?.seed).toBeNull()
    expect(shell.calls.some(c => c.startsWith('go run ./cmd/stage-seed clean --instance z9 --confirm'))).toBe(true)
    const comment = readFileSync(join(out, 'comment.md'), 'utf8')
    expect(comment.split('\n')[0]).toBe(STAGE_CHECK_HEADING)
    expect(comment).toContain('Result: **PASS**')
    expect(comment).toContain('Every changed user-facing path is covered')
    expect(comment).toContain(`releases/download/${releaseTag(7)}/venues-alert-arrival--visitor-checks-light-1440-page.png`)
    expect(readdirSync(join(out, 'publish'))).toContain('venues-venue-page--facts.json')
    expect(logs.some(l => l.includes(`gh pr comment 7 --body-file ${join(out, 'comment.md')}`))).toBe(true)
    expect(logs.some(l => l === `  | ${STAGE_CHECK_HEADING}`)).toBe(true)
    expect(existsSync(join(out, 'stage-verify-post-merge-z9.lock'))).toBe(false)
  })

  it('waits for the batch that carried the pull request, and checks the pull request\'s own paths', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'], servedAfter: 1, inBatch: true }))
    const r = await postMerge({ ...options, outDir: out }, deps(shell))
    expect(r.exit).toBe(0)
    expect(sleeps).toBe(1)
    expect(shell.calls.filter(c => c.startsWith('git diff'))).toEqual([`git diff --no-renames --name-only ${MERGE}^1 ${MERGE}`])
    expect(logs).toContain('reached main in batch #20 (bbbbbbbbb on main); waiting for stage to serve that or a later commit')
    expect(r.comment).toContain('after merge `aaaaaaaaa`, which reached main in batch #20 (bbbbbbbbb on main). Stage: frontend serves bbbbbbbbb')
    expect(logs.some(l => l.includes('gh pr comment 7 '))).toBe(true)
  })

  it('reports PARTIAL and exits 1 when a changed user-facing path has no entry, though every entry passed', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts', 'frontend/app/brand-new/page.tsx'] }))
    const r = await postMerge({ ...options, outDir: out }, deps(shell))
    expect(r.exit).toBe(1)
    expect(r.comment).toContain('Result: **PARTIAL**')
    expect(r.comment).toContain('`frontend/app/brand-new/page.tsx`')
  })

  it('writes no comment and runs nothing when no entry covers the change', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/app/brand-new/page.tsx'] }))
    const r = await postMerge({ ...options, outDir: out }, deps(shell))
    expect(r).toEqual({ exit: 1, comment: null })
    expect(existsSync(join(out, 'comment.md'))).toBe(false)
    expect(shell.calls.some(c => c.startsWith('go '))).toBe(false)
  })

  it('refuses a checkout that does not contain the merge, before waiting or seeding', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'], headHasMerge: false }))
    await expect(postMerge({ ...options, outDir: out }, deps(shell))).rejects.toThrow(/does not contain merge/)
    expect(shell.calls.some(c => c.startsWith('vercel') || c.startsWith('go '))).toBe(false)
  })

  it('treats a passing CLI error as not served yet, and gives up after repeated ones', async () => {
    const once = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'], pollErrors: 1 }))
    expect((await postMerge({ ...options, outDir: out }, deps(once))).exit).toBe(0)
    expect(logs.some(l => l.includes('could not read stage'))).toBe(true)
    const always = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'], pollErrors: 100 }))
    await expect(postMerge({ ...options, outDir: mkdtempSync(join(tmpdir(), 'post-merge-')) }, deps(always))).rejects.toThrow(/vercel/)
  })

  it('counts an answer that is not JSON as a poll error, not a crash', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'], pollGarbage: 1 }))
    expect((await postMerge({ ...options, outDir: out }, deps(shell))).exit).toBe(0)
    expect(logs.some(l => l.includes('could not read stage'))).toBe(true)
  })

  it('takes over a lock left by a run that died', async () => {
    // A pid far above any real one reads as not alive.
    writeFileSync(join(out, 'stage-verify-post-merge-z9.lock'), '2147483646')
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
    expect((await postMerge({ ...options, outDir: out }, deps(shell))).exit).toBe(0)
    expect(existsSync(join(out, 'stage-verify-post-merge-z9.lock'))).toBe(false)
  })

  it('refuses a lock whose holder cannot be read instead of taking it over', async () => {
    writeFileSync(join(out, 'stage-verify-post-merge-z9.lock'), '')
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
    await expect(postMerge({ ...options, outDir: out }, deps(shell))).rejects.toThrow(/holds seed instance z9/)
  })

  it('waits out the grace period for a run that ignores the stop, then goes on', async () => {
    vi.useFakeTimers()
    try {
      const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
      const d = { ...deps(shell), entryTimeoutMs: 1_000 }
      const runEntry = d.runEntry
      let stopped = false
      d.runEntry = async (name, dir, seed, signal) => {
        if (name !== 'venues.alert-arrival') return runEntry(name, dir, seed, signal)
        signal.addEventListener('abort', () => void (stopped = true))
        return new Promise<number>(() => {})
      }
      let settled = false
      const done = postMerge({ ...options, outDir: out }, d).finally(() => void (settled = true))
      // At the timeout the run is told to stop, but the wait is not over: a
      // stopped run gets the grace period to record its runs and exit.
      await vi.advanceTimersByTimeAsync(1_000 + 10)
      expect(stopped).toBe(true)
      expect(settled).toBe(false)
      expect(ran).toEqual([])
      await vi.advanceTimersByTimeAsync(STOP_GRACE_MS)
      expect(settled).toBe(false)
      expect(ran).toEqual([])
      await vi.advanceTimersByTimeAsync(10_000)
      const r = await done
      expect(r.exit).toBe(1)
      expect(ran.map(x => x.name)).toEqual(['venues.venue-page'])
    } finally {
      vi.useRealTimers()
    }
  })

  it('counts a half-written facts file as no runs instead of ending the whole check', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
    const d = deps(shell)
    const runEntry = d.runEntry
    d.runEntry = async (name, dir, seed, signal) => {
      if (name !== 'venues.alert-arrival') return runEntry(name, dir, seed, signal)
      ran.push({ name, seed })
      mkdirSync(dir, { recursive: true })
      writeFileSync(join(dir, 'facts.json'), '{"runs": [{"role": "vis')
      return 143
    }
    const r = await postMerge({ ...options, outDir: out }, d)
    expect(r.exit).toBe(1)
    expect(r.comment).toContain('Result: **FAIL**')
    expect(ran.map(x => x.name)).toEqual(['venues.alert-arrival', 'venues.venue-page'])
    expect(logs.some(l => l.includes('counted as no runs'))).toBe(true)
  })

  it('refuses while another live run holds the instance', async () => {
    writeFileSync(join(out, 'stage-verify-post-merge-z9.lock'), String(process.ppid))
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
    await expect(postMerge({ ...options, outDir: out }, deps(shell))).rejects.toThrow(/holds seed instance z9/)
    expect(shell.calls.some(c => c.startsWith('go '))).toBe(false)
  })

  it('publishes the screenshots of passing runs only', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
    const d = deps(shell)
    d.runEntry = async (name, dir) => {
      ran.push({ name, seed: null })
      mkdirSync(dir, { recursive: true })
      const bad = { ...passingRun('user', 'checks', 'light', 1440, 'card'), pass: false }
      const runs = [passingRun('visitor', 'checks', 'light', 1440, 'page'), bad]
      for (const r of runs) for (const f of r.screenshots) writeFileSync(join(dir, f), 'png')
      writeFileSync(join(dir, 'facts.json'), JSON.stringify({ testLocation: TEST_PLACE_LABEL, runs }))
      return 1
    }
    await postMerge({ ...options, outDir: out }, d)
    const published = readdirSync(join(out, 'publish'))
    expect(published).toContain('venues-venue-page--visitor-checks-light-1440-page.png')
    expect(published.some(f => f.includes('user-checks-light-1440'))).toBe(false)
  })

  it.each([
    ['the line names another place', { landmarks: [{ text: 'Showing Sampleton, ZZ (from your location) — change' }] }],
    ['a run was flagged for another place', { strayPlace: true }],
  ])('leaves nothing to publish when %s', async (_what, extra) => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
    const d = deps(shell)
    const runEntry = d.runEntry
    d.runEntry = async (name, dir, seed, signal) => {
      const exit = await runEntry(name, dir, seed, signal)
      if (name === 'venues.venue-page') writeFileSync(join(dir, 'facts.json'), JSON.stringify({ testLocation: TEST_PLACE_LABEL, runs: [{ ...passingRun('visitor', 'checks', 'light', 1440, 'page'), ...extra }] }))
      return exit
    }
    const r = await postMerge({ ...options, outDir: out }, d)
    expect(r).toEqual({ exit: 1, comment: null })
    expect(existsSync(join(out, 'publish'))).toBe(false)
    expect(existsSync(join(out, 'comment.md'))).toBe(false)
    expect(logs.some(l => l.startsWith('STOPPED'))).toBe(true)
    expect(logs.join('\n')).not.toMatch(/Sampleton|gh release create|gh pr comment/)
    expect(shell.calls.some(c => c.startsWith('go run ./cmd/stage-seed clean --instance z9'))).toBe(true)
  })

  it('never cleans the standing instance', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
    await postMerge({ ...options, instance: 'a', outDir: out }, deps(shell))
    expect(shell.calls.some(c => c.includes('stage-seed clean'))).toBe(false)
  })

  it('gives up with exit 2, seeding and running nothing, when stage never serves the merge', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'], servedAfter: 1_000 }))
    const r = await postMerge({ ...options, waitMinutes: 2, outDir: out }, deps(shell))
    expect(r.exit).toBe(2)
    expect(ran).toEqual([])
    expect(shell.calls.some(c => c.startsWith('go '))).toBe(false)
    expect(existsSync(join(out, 'comment.md'))).toBe(false)
  })

  it('records an entry that never returns as failed and goes on to the next', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'] }))
    const d = { ...deps(shell), entryTimeoutMs: 20 }
    const runEntry = d.runEntry
    let stopped = false
    d.runEntry = async (name, dir, seed, signal) => {
      if (name !== 'venues.alert-arrival') return runEntry(name, dir, seed, signal)
      return new Promise<number>(done => signal.addEventListener('abort', () => {
        stopped = true
        done(143)
      }))
    }
    const r = await postMerge({ ...options, outDir: out }, d)
    expect(r.exit).toBe(1)
    expect(ran.map(x => x.name)).toEqual(['venues.venue-page'])
    expect(stopped).toBe(true)
    expect(logs.some(l => l.includes('venues.alert-arrival did not finish'))).toBe(true)
  })

  it('records an entry whose seed failed as not run, still runs the others, and fails', async () => {
    const shell = fakeShell(rules({ changed: ['frontend/features/venues/alertDay.ts'], seedFails: true }))
    const r = await postMerge({ ...options, outDir: out }, deps(shell))
    expect(r.exit).toBe(1)
    expect(ran.map(x => x.name)).toEqual(['venues.venue-page'])
    expect(r.comment).toContain('Not run: seed venue-alert failed')
  })
})

describe('renderComment', () => {
  const entry = loadEntries().entries.find(e => e.name === 'venues.venue-page')!

  it('names the failing step of a failed run', () => {
    const failed: RunRecord = {
      ...passingRun('visitor', 'checks', 'light', 390, 'page'),
      pass: false,
      steps: [{ status: 'fail', step: 2, description: 'expect visible role=heading', detail: '0 match(es)' }],
    }
    const comment = renderComment({
      pr: { number: 7, title: 't', url: 'u', headRefName: 'h', mergeSha: MERGE, mergedAt: 'x' },
      batch: null,
      repo: 'o/r',
      date: new Date(Date.UTC(2026, 11, 12)),
      served: { backend: null, frontend: { sha: MERGE, detail: 'frontend serves aaaaaaaaa (READY)' }, ready: true },
      instance: 'a',
      seeds: new Map(),
      outcomes: [{ entry, paths: ['frontend/features/venues/x.tsx'], exit: 1, skipped: null, runs: [failed], published: new Map() }],
      uncovered: [],
    })
    expect(comment).toContain('Result: **FAIL**. 1 of 1 run failed.')
    expect(comment).toContain('FAIL visitor checks light 390: step 2 expect visible role=heading: 0 match(es)')
    expect(comment).toContain('Every changed user-facing path is covered')
    expect(comment).toContain('Run on 2026-12-12')
  })
})
