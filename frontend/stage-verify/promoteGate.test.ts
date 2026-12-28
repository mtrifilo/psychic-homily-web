import { describe, expect, it } from 'vitest'
import { fakeShell } from './fakeShell'
import { promoteGate, renderGate } from './promoteGate'

const sha = (c: string) => c.repeat(40)

const FORMAT = 'git log --first-parent --format=%H%x09%P%x09%s'
const gateOfBatch = (comments: Record<string, string>, userFacing = ['c', 'd', 'e']) => {
  const batchShell = fakeShell([
    { match: `${FORMAT} x..y`, reply: { stdout: `${sha('a')}\t${sha('0')} ${sha('b')}\tMerge pull request #20 from o/nightly\n` } },
    {
      match: `${FORMAT} ${sha('0')}..${sha('b')}`,
      reply: {
        stdout: [`${sha('b')}\t${sha('c')} ${sha('1')}\tMerge pull request #23 from o/c`, `${sha('c')}\t${sha('d')} ${sha('2')}\tMerge pull request #22 from o/b`, `${sha('d')}\t${sha('e')}\tresolve a clash`, `${sha('e')}\t${sha('0')} ${sha('3')}\tMerge pull request #21 from o/a`].join('\n'),
      },
    },
    { match: 'git diff --no-renames --name-only', reply: line => ({ stdout: userFacing.some(c => line.endsWith(sha(c))) ? 'frontend/features/venues/alertDay.ts' : 'docs/x.md' }) },
    {
      match: 'gh pr view',
      reply: line => {
        const result = comments[line.split(' ')[3]]
        return { stdout: JSON.stringify({ comments: result ? [{ body: `## Stage check after merge\n\nResult: **${result}**.`, authorAssociation: 'OWNER' }] : [] }) }
      },
    },
  ])
  const g = promoteGate(batchShell, 'x..y', '/r')
  return { g, text: renderGate('x..y', g), calls: batchShell.calls }
}

describe('promoteGate', () => {
  const files: Record<string, string[]> = {
    [sha('a')]: ['frontend/app/notifications/page.tsx'],
    [sha('b')]: ['frontend/features/venues/alertDay.test.ts', 'backend/internal/api/handlers/catalog/venue_test.go'],
    [sha('c')]: ['backend/internal/services/notification/email_templates.go'],
    [sha('d')]: ['frontend/components/shared/SaveButton.tsx'],
    [sha('e')]: ['frontend/features/venues/alertDay.ts'],
  }
  const comments: Record<string, string[]> = {
    '11': ['## Stage check after merge (2026-12-12)\n...'],
    '13': ['looks good', 'Stage check after merge, by hand'],
    '14': ['## Stage check after merge\n\nResult: **PARTIAL**. 1 entry'],
  }
  const shell = fakeShell([
    {
      match: 'git log --first-parent',
      reply: {
        // One parent each, as a squash merge leaves it: nothing to look inside.
        stdout: [`${sha('a')}\t${sha('0')}\tMerge pull request #11 from x/a`, `${sha('b')}\t${sha('0')}\tMerge pull request #12 from x/b`, `${sha('c')}\t${sha('0')}\tMerge pull request #13 from x/c`, `${sha('e')}\t${sha('0')}\tMerge pull request #14 from x/e`, `${sha('d')}\t${sha('0')}\tdirect push`].join('\n'),
      },
    },
    { match: 'git diff --no-renames --name-only', reply: line => ({ stdout: files[line.split(' ').at(-1)!].join('\n') }) },
    { match: 'gh pr view', reply: line => ({ stdout: JSON.stringify({ comments: (comments[line.split(' ')[3]] ?? []).map(body => ({ body, authorAssociation: 'OWNER' })) }) }) },
  ])

  it('lists the user-facing merged pull requests without a stage check comment, and commits that name none', () => {
    const g = promoteGate(shell, 'origin/production..origin/main', '/r')
    expect(g.lacking.map(r => r.pr)).toEqual([13])
    expect(g.direct.map(r => r.sha)).toEqual([sha('d')])
    // A test-only pull request is not user-facing, so its comments are never read.
    expect(g.rows.find(r => r.pr === 12)).toMatchObject({ userFacing: 0, check: null })
    expect(g.notPassed.map(r => r.pr)).toEqual([14])
    expect(shell.calls.filter(c => c.startsWith('gh pr view 12'))).toEqual([])
    const text = renderGate('origin/production..origin/main', g)
    expect(text).toContain('Lacking a "## Stage check after merge" comment (1): #13')
    expect(text).toContain('#11  user-facing (1 path(s)), stage check: by hand (no result line)  a')
    expect(text).toContain('Stage check reported FAIL or PARTIAL (1): #14 PARTIAL')
    expect(text).toContain('check by hand')
  })

  describe('a batch', () => {
    it('is listed as the pull requests inside it, and a commit of none is left to check by hand', () => {
      const { g, text } = gateOfBatch({ '21': 'PASS' })
      expect(g.rows.map(r => r.pr)).toEqual([23, 22, null, 21])
      expect(g.lacking.map(r => r.pr)).toEqual([22])
      expect(text).toContain('3 merged pull request(s), 2 user-facing')
      expect(text).toContain('#21  user-facing (1 path(s)), stage check: PASS  a  [batch #20]')
      expect(text).toContain('Commits in a batch that belong to no pull request (check by hand): ddddddddd in batch #20')
      expect(text).not.toContain("Commits on main's first-parent line")
    })

    it('lends its stage check to the pull requests with none of their own, and is read once', () => {
      const { g, text, calls } = gateOfBatch({ '20': 'PARTIAL', '21': 'PASS' })
      expect(g.lacking).toEqual([])
      expect(g.rows.find(r => r.pr === 21)).toMatchObject({ check: 'pass', checkOnBatch: false })
      expect(text).toContain('Stage check reported FAIL or PARTIAL (1): #22 PARTIAL on batch #20')
      expect(gateOfBatch({ '20': 'PASS' }).calls.filter(c => c.startsWith('gh pr view 20'))).toHaveLength(1)
      expect(calls.some(c => c.startsWith('gh pr view 23'))).toBe(false)
    })
  })

  it('reports a batch whose own check failed when every pull request in it passed alone', () => {
    const { text } = gateOfBatch({ '20': 'FAIL', '21': 'PASS', '22': 'PASS' })
    expect(text).toContain('#22  user-facing (1 path(s)), stage check: PASS  b  [batch #20]')
    expect(text).toContain('Stage check of a whole batch reported FAIL or PARTIAL (1): batch #20 FAIL')
    expect(gateOfBatch({ '20': 'PARTIAL', '21': 'PASS', '22': 'PASS' }).text).toContain('batch #20 PARTIAL')
    // Already on #22's row, which has no check of its own.
    expect(gateOfBatch({ '20': 'FAIL', '21': 'PASS' }).text).not.toContain('whole batch')
  })

  it('reports a failed batch check when only a commit of no pull request in it is user-facing', () => {
    const { text } = gateOfBatch({ '20': 'FAIL' }, ['d'])
    expect(text).toContain('ddddddddd  not a pull request merge, user-facing (1 path(s))  resolve a clash  [batch #20]')
    expect(text).toContain('Stage check of a whole batch reported FAIL or PARTIAL (1): batch #20 FAIL')
  })

  it('says so when nothing lacks evidence', () => {
    const text = renderGate('x..y', { rows: [], lacking: [], notPassed: [], notPassedBatches: [], direct: [] })
    expect(text).toContain('Every user-facing pull request in the range has')
  })
})
