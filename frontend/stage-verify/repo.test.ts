import { describe, expect, it } from 'vitest'
import { fakeShell } from './fakeShell'
import { checkRange, filesInRange, filesOfMerge, firstParentCommits, hasStageCheckComment, isAncestor, mainLineSince, mergedPr, prNumberOf } from './repo'

const A = 'a'.repeat(40)
const B = 'b'.repeat(40)
const C = 'c'.repeat(40)

describe('checkRange', () => {
  it.each(['origin/production..origin/main', 'prod-2026-12-06.1..origin/main', `${A}..${B}`])('accepts %s', range => {
    expect(checkRange(range)).toBe(range)
  })

  it.each(['main', 'a...b', '--output=x..main', 'a..b..c', 'a b..c'])('refuses %s', range => {
    expect(() => checkRange(range)).toThrow()
  })
})

describe('prNumberOf', () => {
  it.each([
    ['Merge pull request #2497 from mtrifilo/PSY-2665/venue', 2497],
    ['PSY-2665: venue page marks New (#2497)', 2497],
    ['PSY-2665: a direct commit', null],
    ['Merge branch main', null],
  ])('%s -> %s', (subject, want) => {
    expect(prNumberOf(subject)).toBe(want)
  })
})

describe('git reads', () => {
  it('lists a range\'s paths with renames split, so old and new paths both count', () => {
    const shell = fakeShell([{ match: 'git log --no-renames --name-only', reply: { stdout: 'b.ts\n\na.ts\nb.ts\n' } }])
    expect(filesInRange(shell, 'origin/main..HEAD', '/repo')).toEqual(['a.ts', 'b.ts'])
    expect(shell.calls[0]).toBe('git log --no-renames --name-only --format= origin/main..HEAD')
  })

  it('diffs a merge against its first parent', () => {
    const shell = fakeShell([{ match: 'git diff', reply: { stdout: 'x\n' } }])
    expect(filesOfMerge(shell, A, '/repo')).toEqual(['x'])
    expect(shell.calls[0]).toBe(`git diff --no-renames --name-only ${A}^1 ${A}`)
    expect(() => filesOfMerge(shell, '--help', '/repo')).toThrow()
  })

  it('reads first-parent commits with their pull request numbers', () => {
    const shell = fakeShell([{ match: 'git log --first-parent', reply: { stdout: `${A}\tMerge pull request #2 from x/y\n${B}\tdirect fix\n` } }])
    expect(firstParentCommits(shell, 'x..y', '/repo')).toEqual([
      { sha: A, subject: 'Merge pull request #2 from x/y', pr: 2 },
      { sha: B, subject: 'direct fix', pr: null },
    ])
  })

  it('tells ancestor, not ancestor and unknown apart', () => {
    expect(isAncestor(fakeShell([{ match: 'git merge-base', reply: { code: 0 } }]), A, B, '/r')).toBe(true)
    expect(isAncestor(fakeShell([{ match: 'git merge-base', reply: { code: 1 } }]), A, B, '/r')).toBe(false)
    expect(() => isAncestor(fakeShell([{ match: 'git merge-base', reply: { code: 128 } }]), A, B, '/r')).toThrow(/fetched/)
  })

  it('takes main\'s first-parent line down to the merge, and refuses a merge not on it', () => {
    const shell = fakeShell([{ match: 'git rev-list', reply: { stdout: `${C}\n${B}\n${A}\n` } }])
    expect(mainLineSince(shell, B, 'origin/main', '/r')).toEqual([C, B])
    expect(() => mainLineSince(shell, 'd'.repeat(40), 'origin/main', '/r')).toThrow(/first-parent/)
  })
})

describe('GitHub reads', () => {
  it('refuses a pull request that is not merged', () => {
    const shell = fakeShell([{ match: 'gh pr view', reply: { stdout: JSON.stringify({ number: 1, title: 't', url: 'u', state: 'OPEN', headRefName: 'h', mergeCommit: null, mergedAt: null }) } }])
    expect(() => mergedPr(shell, 1, '/r')).toThrow(/open, not merged/)
  })

  it.each([
    ['the exact heading', '## Stage check after merge\n\nRun ...', true],
    ['the heading with a date', 'intro\n## Stage check after merge (2026-12-12)\n...', true],
    ['the heading quoted mid-line', 'see the "## Stage check after merge" comment', false],
    ['a longer heading', '## Stage check after merged code', false],
    ['a lower heading level', '### Stage check after merge', false],
  ])('a comment with %s counts as evidence: %s', (_, body, want) => {
    const shell = fakeShell([{ match: 'gh pr view', reply: { stdout: JSON.stringify({ comments: [{ body: 'unrelated' }, { body }] }) } }])
    expect(hasStageCheckComment(shell, 7, '/r')).toBe(want)
  })
})
