import { describe, expect, it } from 'vitest'
import { fillSeedValues, parseSeedResult, placeholderProblems, placeholdersIn } from './seedValues'

const ALERT = 'result scenario=venue-alert instance=b dry_run=false venue_id=170 venue_slug=psy-stage-test-venue-b-tucson-az day=2026-12-12 listed=1,2,3'

describe('parseSeedResult', () => {
  it('reads a confirmed venue-alert line', () => {
    const r = parseSeedResult(ALERT)
    expect(r.scenario).toBe('venue-alert')
    expect(r.values).toMatchObject({ instance: 'b', venue_slug: 'psy-stage-test-venue-b-tucson-az', day: '2026-12-12', listed: '1,2,3' })
  })

  it('reads the four show slugs of a party-nights line', () => {
    const slugs = 'disco_slug=t-disco dj_night_slug=t-dj-night concert_slug=t-concert mixed_slug=t-mixed'
    const line = `result scenario=party-nights instance=a dry_run=false venue_id=1 venue_slug=s ${slugs}`
    expect(parseSeedResult(line).values).toMatchObject({ disco_slug: 't-disco', dj_night_slug: 't-dj-night', concert_slug: 't-concert', mixed_slug: 't-mixed' })
    expect(() => parseSeedResult(line.replace(' mixed_slug=t-mixed', ''))).toThrow(/no mixed_slug/)
  })

  it.each([
    ['a dry run', ALERT.replace('dry_run=false', 'dry_run=true')],
    ['another line', 'venue-alert: venue 170'],
    ['an unknown scenario', ALERT.replace('venue-alert', 'nope')],
    ['a missing key', ALERT.replace(' day=2026-12-12', '')],
    ['a value with a slash', ALERT.replace('venue_slug=psy-stage-test-venue-b-tucson-az', 'venue_slug=../x')],
    ['a field without =', `${ALERT} oops`],
  ])('refuses %s', (_, line) => {
    expect(() => parseSeedResult(line)).toThrow()
  })
})

describe('placeholders', () => {
  const steps = [{ action: 'goto', path: '/venues/{seed.venue_slug}#added-{seed.day}' }, { target: { text: 'Venue {seed.instance}' } }]

  it('finds every key named anywhere', () => {
    expect(placeholdersIn(steps)).toEqual(['day', 'instance', 'venue_slug'])
  })

  it('accepts keys of the entry\'s scenario and names the rest', () => {
    expect(placeholderProblems('x.y', 'venue-alert', steps)).toEqual([])
    expect(placeholderProblems('x.y', 'saved-shows', steps)).toEqual(['x.y: {seed.day} is not in the saved-shows result (instance, venue_id, venue_slug, saved, other_saves)'])
    expect(placeholderProblems('x.y', null, steps)[0]).toMatch(/needs a seed scenario/)
    expect(placeholderProblems('x.y', null, [{ path: '/plain' }])).toEqual([])
  })

  it('fills values without touching the original', () => {
    const filled = fillSeedValues(steps, parseSeedResult(ALERT).values)
    expect(filled[0]).toEqual({ action: 'goto', path: '/venues/psy-stage-test-venue-b-tucson-az#added-2026-12-12' })
    expect(filled[1]).toEqual({ target: { text: 'Venue b' } })
    expect(steps[0].path).toContain('{seed.venue_slug}')
    expect(() => fillSeedValues(steps, { instance: 'b' })).toThrow(/no seed value/)
  })
})
