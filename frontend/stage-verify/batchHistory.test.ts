import { execFileSync } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest'
import { broughtInBy, filesOfMerge, firstParentCommits, mainCommitCarrying, mainLineSince } from './repo'
import { realShell } from './shell'

/**
 * The batch rule against histories real git made, because the rule is about
 * the shape of the history and a fake shell would only repeat its assumptions.
 */
describe('pull requests in a real history', () => {
  let dir: string
  let clock = 1_700_000_000
  const at: Record<string, string> = {}

  const git = (...args: string[]) => {
    clock += 60
    const env = { ...process.env, GIT_AUTHOR_DATE: `${clock} +0000`, GIT_COMMITTER_DATE: `${clock} +0000` }
    return execFileSync('git', ['-c', 'user.name=t', '-c', 'user.email=t@example.com', '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', ...args], { cwd: dir, env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim()
  }
  const commit = (file: string, subject: string) => {
    writeFileSync(join(dir, file), subject)
    git('add', file)
    git('commit', '-q', '-m', subject)
    return git('rev-parse', 'HEAD')
  }
  const merge = (branch: string, subject: string) => {
    git('merge', '-q', '--no-ff', '-m', subject, branch)
    return git('rev-parse', 'HEAD')
  }
  const branch = (name: string, from: string) => git('checkout', '-q', '-b', name, from)
  const mainCommit = (sha: string) => firstParentCommits(realShell, `${git('rev-parse', `${sha}^1`)}..${sha}`, dir)[0]
  const brought = (sha: string) => broughtInBy(realShell, mainCommit(sha), dir)

  beforeAll(() => {
    // Inside a git hook these point every git command at the hook's repository.
    for (const name of Object.keys(process.env).filter(n => n.startsWith('GIT_'))) vi.stubEnv(name, undefined)
    dir = mkdtempSync(join(tmpdir(), 'batch-history-'))
    git('init', '-q', '-b', 'main')
    commit('base.ts', 'base')
    for (const n of [1, 2, 3]) {
      branch(`pr-${n}`, 'main')
      commit(`pr-${n}.ts`, `work ${n}`)
    }

    // An ordinary branch that merged main into itself after main moved.
    git('checkout', '-q', 'main')
    at.squash = commit('squash.ts', 'Squashed work (#9)')
    git('checkout', '-q', 'pr-3')
    merge('main', "Merge branch 'main' into pr-3")
    commit('pr-3-more.ts', 'more work 3')
    git('checkout', '-q', 'main')
    at.ordinary = merge('pr-3', 'Merge pull request #3 from o/pr-3')

    // A batch of two with a fix between them, on a branch no name rule knows,
    // merged after main had moved on.
    branch('nightly', 'main')
    at.first = merge('pr-1', 'Merge pull request #1 from o/pr-1')
    at.fix = commit('fix.ts', 'Resolve the clash (#1)')
    at.second = merge('pr-2', 'Merge pull request #2 from o/pr-2')
    git('checkout', '-q', 'main')
    at.direct = commit('direct.ts', 'pushed to main')
    at.batch = merge('nightly', 'Merge pull request #10 from o/nightly')

    // A pull request whose branch took in another one stacked on it.
    branch('parent', 'main')
    commit('parent.ts', 'parent work')
    branch('child', 'parent')
    commit('child.ts', 'child work')
    git('checkout', '-q', 'parent')
    at.child = merge('child', 'Merge pull request #5 from o/child')
    git('checkout', '-q', 'main')
    at.stack = merge('parent', 'Merge pull request #4 from o/parent')

    // A batch that holds one pull request.
    branch('pr-6', 'main')
    commit('pr-6.ts', 'work 6')
    branch('single', 'main')
    at.only = merge('pr-6', 'Merge pull request #6 from o/pr-6')
    git('checkout', '-q', 'main')
    at.batchOfOne = merge('single', 'Merge pull request #11 from o/single')
  }, 120_000)
  afterAll(() => {
    vi.unstubAllEnvs()
    rmSync(dir, { recursive: true, force: true })
  })

  it('names the pull requests inside a batch, newest first, and the commit that belongs to none', () => {
    const batch = mainCommit(at.batch)
    expect(brought(at.batch).map(c => [c.sha, c.pr, c.batch])).toEqual([
      [at.second, 2, batch],
      [at.fix, null, batch],
      [at.first, 1, batch],
    ])
    expect(brought(at.batchOfOne).map(c => [c.sha, c.pr])).toEqual([[at.only, 6]])
  })

  it('takes a pull request in a batch to have changed its own paths only', () => {
    expect(filesOfMerge(realShell, at.second, dir)).toEqual(['pr-2.ts'])
  })

  it.each([
    ['a branch with main merged into it', 'ordinary', 3],
    ['a branch with a stacked pull request merged into it', 'stack', 4],
    ['a squash merge', 'squash', 9],
    ['a direct commit', 'direct', null],
  ])('leaves %s as one commit', (_, name, pr) => {
    expect(brought(at[name])).toEqual([{ ...mainCommit(at[name]), pr, batch: null }])
  })

  it('finds the commit on main that carries a merge: itself, or its batch', () => {
    const carrying = (sha: string) => mainCommitCarrying(realShell, sha, 'main', dir).sha
    expect(carrying(at.ordinary)).toBe(at.ordinary)
    expect(carrying(at.first)).toBe(at.batch)
    expect(carrying(at.second)).toBe(at.batch)
    expect(carrying(at.only)).toBe(at.batchOfOne)
    expect(mainLineSince(realShell, carrying(at.first), 'main', dir)).toEqual([at.batchOfOne, at.stack, at.batch])
  })

  it('refuses a merge that no commit on main brought in as a pull request', () => {
    // Merged into another pull request's branch, not into main or a batch.
    expect(() => mainCommitCarrying(realShell, at.child, 'main', dir)).toThrow(/first-parent line/)
    // Not on main at all: main before the batch landed.
    expect(() => mainCommitCarrying(realShell, at.first, at.direct, dir)).toThrow(/first-parent line/)
  })
})
