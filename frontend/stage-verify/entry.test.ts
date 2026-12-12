import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'
import { EntrySchema, entrySequences, loadEntries } from './entry'

const base = {
  name: 'admin.console',
  title: 'Admin console',
  roles: ['admin'],
  seed: null,
  reach: [{ action: 'goto', path: '/admin' }],
  checks: [{ action: 'expect', check: 'visible', target: { role: 'heading', name: 'Admin Console' } }],
}

function problemsOf(raw: unknown): string[] {
  const parsed = EntrySchema.safeParse(raw)
  return parsed.success ? [] : parsed.error.issues.map(i => i.message)
}

describe('the committed feature map', () => {
  it('every entry is valid', () => {
    const { entries, problems } = loadEntries()
    expect(problems).toEqual([])
    expect(entries.length).toBeGreaterThanOrEqual(3)
  })

  it('has the visitor, user and admin examples, the admin one refused for user', () => {
    const { entries } = loadEntries()
    const byName = new Map(entries.map(e => [e.name, e]))
    expect(byName.get('venues.venue-page')?.roles).toEqual(['visitor'])
    expect(byName.get('settings.account')?.roles).toEqual(['user'])
    const admin = byName.get('admin.console')!
    expect(admin.roles).toEqual(['admin'])
    expect(admin.refusedFor.flatMap(g => g.roles)).toContain('user')
  })
})

describe('entry validation', () => {
  it('accepts a minimal entry', () => {
    expect(problemsOf(base)).toEqual([])
  })

  it.each([
    ['a name without an area', { ...base, name: 'console' }],
    ['an unknown role', { ...base, roles: ['owner'] }],
    ['no roles', { ...base, roles: [] }],
    ['a missing seed field', Object.fromEntries(Object.entries(base).filter(([key]) => key !== 'seed'))],
    ['an unknown field', { ...base, seeds: 'x' }],
    ['a reach that does not start at a page', { ...base, reach: [{ action: 'click', target: { text: 'x' } }] }],
    ['checks with no positive expect', { ...base, checks: [{ action: 'screenshot', name: 'x' }] }],
    ['a role both allowed and refused', { ...base, refusedFor: [{ roles: ['admin'], steps: base.reach.concat(base.checks as never) }] }],
    [
      'a role refused twice',
      {
        ...base,
        refusedFor: [
          { roles: ['user'], steps: [...base.reach, { action: 'expect', check: 'visible', target: { role: 'main' } }] },
          { roles: ['user'], steps: [...base.reach, { action: 'expect', check: 'visible', target: { role: 'main' } }] },
        ],
      },
    ],
    ['a refusal that checks only absence', { ...base, refusedFor: [{ roles: ['user'], steps: [...base.reach, { action: 'expect', check: 'absent', target: { text: 'x' } }] }] }],
    ['a transition that checks nothing', { ...base, transitions: [{ name: 'back', steps: [{ action: 'back' }] }] }],
    ['a screenshot named like the driver\'s own', { ...base, checks: [...base.checks, { action: 'screenshot', name: 'end' }] }],
  ])('rejects %s', (_, raw) => {
    expect(problemsOf(raw).length).toBeGreaterThan(0)
  })

  it('runs reach before checks and before each transition, and refusals alone', () => {
    const entry = EntrySchema.parse({
      ...base,
      transitions: [{ name: 'back', steps: [{ action: 'back' }, { action: 'expect', check: 'visible', target: { role: 'main' } }] }],
      refusedFor: [
        { roles: ['user'], steps: [{ action: 'goto', path: '/admin' }, { action: 'expect', check: 'visible', target: { role: 'main' } }] },
      ],
    })
    const sequences = entrySequences(entry)
    expect(sequences.map(s => [s.phase, s.roles, s.steps.length, s.everyLayout])).toEqual([
      ['checks', ['admin'], 2, true],
      ['transition-back', ['admin'], 3, false],
      ['refused', ['user'], 2, false],
    ])
  })
})

describe('loadEntries', () => {
  let dir: string
  afterEach(() => rmSync(dir, { recursive: true, force: true }))

  it('reports invalid JSON, schema errors and a misnamed file, by file', () => {
    dir = mkdtempSync(join(tmpdir(), 'entries-'))
    writeFileSync(join(dir, 'admin.console.json'), JSON.stringify(base))
    writeFileSync(join(dir, 'broken.json'), '{')
    writeFileSync(join(dir, 'bad.json'), JSON.stringify({ ...base, name: 'bad' }))
    writeFileSync(join(dir, 'admin.other.json'), JSON.stringify(base))
    const { entries, problems } = loadEntries(dir)
    expect(entries.map(e => e.name)).toEqual(['admin.console'])
    expect(problems.some(p => p.startsWith('broken.json'))).toBe(true)
    expect(problems.some(p => p.startsWith('bad.json'))).toBe(true)
    expect(problems).toContain('admin.other.json: the file must be named admin.console.json')
  })
})
