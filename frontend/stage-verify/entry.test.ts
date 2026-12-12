import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, relative } from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'
import { globToRegExp, isUserFacing } from './coverage'
import { EntrySchema, entrySequences, loadEntries, needsSeedValues, withSeedValues } from './entry'
import { parseSeedResult } from './seedValues'

const base = {
  name: 'admin.console',
  title: 'Admin console',
  roles: ['admin'],
  seed: null,
  covers: ['frontend/app/admin/**'],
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

  it('has entries for the venue page from an alert, the bell, the home line, the library, the calendar page and the settings calendar card', () => {
    const names = loadEntries().entries.map(e => e.name)
    expect(names).toEqual(
      expect.arrayContaining([
        'venues.alert-arrival',
        'notifications.bell-venue-alert',
        'notifications.venue-alert',
        'library.saved-shows',
        'library.calendar-steps',
        'settings.calendar',
      ])
    )
  })

  it('every covers glob matches at least one user-facing file in the repository', () => {
    const root = join(__dirname, '..', '..')
    const files: string[] = []
    const walk = (dir: string) => {
      for (const d of readdirSync(dir, { withFileTypes: true })) {
        if (['node_modules', '.next', '.git'].includes(d.name)) continue
        const path = join(dir, d.name)
        if (d.isDirectory()) walk(path)
        else files.push(relative(root, path))
      }
    }
    walk(join(root, 'frontend'))
    walk(join(root, 'backend'))
    // A glob that matches only paths the rule does not count never selects
    // its entry, so each must match a user-facing file.
    const facing = files.filter(f => isUserFacing(f))
    const dead = loadEntries().entries.flatMap(e => e.covers.filter(g => !facing.some(f => globToRegExp(g).test(f))).map(g => `${e.name}: ${g}`))
    expect(dead).toEqual([])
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
    ['no covers', Object.fromEntries(Object.entries(base).filter(([key]) => key !== 'covers'))],
    ['empty covers', { ...base, covers: [] }],
    ['a covers glob outside frontend and backend', { ...base, covers: ['docs/**'] }],
    ['a covers glob that does not compile', { ...base, covers: ['frontend/{a,b'] }],
    ['a repeated covers glob', { ...base, covers: ['frontend/app/**', 'frontend/app/**'] }],
    ['an unknown viewport', { ...base, viewports: [768] }],
    ['a transition at a width the entry leaves out', { ...base, viewports: [1440], transitions: [{ name: 't', viewport: 390, steps: [{ action: 'goto', path: '/' }, { action: 'expect', check: 'visible', target: { role: 'main' } }] }] }],
    ['a seed that is not a known scenario', { ...base, seed: 'clean' }],
    ['a seed value with no seed', { ...base, reach: [{ action: 'goto', path: '/venues/{seed.venue_slug}' }] }],
    ['a seed value its scenario does not print', { ...base, seed: 'saved-shows', reach: [{ action: 'goto', path: '/x/{seed.day}' }] }],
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

describe('seed values', () => {
  const seeded = EntrySchema.parse({
    ...base,
    seed: 'venue-alert',
    reach: [{ action: 'goto', path: '/venues/{seed.venue_slug}#added-{seed.day}' }],
    checks: [{ action: 'expect', check: 'visible', target: { role: 'heading', name: 'PSY Stage Test Venue {seed.instance}' } }],
  })
  const line = 'result scenario=venue-alert instance=b dry_run=false venue_id=1 venue_slug=psy-stage-test-venue-b-tucson-az day=2026-12-12 listed=1'

  it('fills an entry from its scenario\'s result line and checks it again', () => {
    expect(needsSeedValues(seeded)).toBe(true)
    const filled = withSeedValues(seeded, parseSeedResult(line))
    expect(filled.reach[0]).toEqual({ action: 'goto', path: '/venues/psy-stage-test-venue-b-tucson-az#added-2026-12-12' })
    expect(needsSeedValues(filled)).toBe(false)
  })

  it('refuses another scenario\'s line', () => {
    const saved = 'result scenario=saved-shows instance=b dry_run=false venue_id=1 venue_slug=s saved=1 other_saves=0'
    expect(() => withSeedValues(seeded, parseSeedResult(saved))).toThrow(/needs seed venue-alert/)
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
