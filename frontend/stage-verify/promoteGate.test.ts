import { describe, expect, it } from 'vitest'
import { fakeShell } from './fakeShell'
import { promoteGate, renderGate } from './promoteGate'

const sha = (c: string) => c.repeat(40)

describe('promoteGate', () => {
  const files: Record<string, string[]> = {
    [sha('a')]: ['frontend/app/notifications/page.tsx'],
    [sha('b')]: ['frontend/features/venues/alertDay.test.ts', 'backend/internal/api/handlers/catalog/venue_test.go'],
    [sha('c')]: ['backend/internal/services/notification/email_templates.go'],
    [sha('d')]: ['frontend/components/shared/SaveButton.tsx'],
  }
  const comments: Record<string, string[]> = {
    '11': ['## Stage check after merge (2026-12-12)\n...'],
    '13': ['looks good', 'Stage check after merge, by hand'],
  }
  const shell = fakeShell([
    {
      match: 'git log --first-parent',
      reply: {
        stdout: [`${sha('a')}\tMerge pull request #11 from x/a`, `${sha('b')}\tMerge pull request #12 from x/b`, `${sha('c')}\tMerge pull request #13 from x/c`, `${sha('d')}\tdirect push`].join('\n'),
      },
    },
    { match: 'git diff --no-renames --name-only', reply: line => ({ stdout: files[line.split(' ').at(-1)!].join('\n') }) },
    { match: 'gh pr view', reply: line => ({ stdout: JSON.stringify({ comments: (comments[line.split(' ')[3]] ?? []).map(body => ({ body })) }) }) },
  ])

  it('lists the user-facing merged pull requests without a stage check comment, and commits that name none', () => {
    const g = promoteGate(shell, 'origin/production..origin/main', '/r')
    expect(g.lacking.map(r => r.pr)).toEqual([13])
    expect(g.direct.map(r => r.sha)).toEqual([sha('d')])
    // A test-only pull request is not user-facing, so its comments are never read.
    expect(g.rows.find(r => r.pr === 12)).toMatchObject({ userFacing: 0, evidence: null })
    expect(shell.calls.filter(c => c.startsWith('gh pr view 12'))).toEqual([])
    const text = renderGate('origin/production..origin/main', g)
    expect(text).toContain('Lacking a "## Stage check after merge" comment (1): #13')
    expect(text).toContain('#11  user-facing (1 path(s)), stage check: yes')
    expect(text).toContain('check by hand')
  })

  it('says so when nothing lacks evidence', () => {
    const text = renderGate('x..y', { rows: [], lacking: [], direct: [] })
    expect(text).toContain('Every user-facing pull request in the range has')
  })
})
