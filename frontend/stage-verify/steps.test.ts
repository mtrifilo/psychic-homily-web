import { describe, expect, it } from 'vitest'
import { describeStep, hasPositiveCheck, parseStepList, sequenceProblems, StepListSchema, type Step } from './steps'

function parse(steps: unknown) {
  return parseStepList(steps, 'test')
}

describe('step parsing', () => {
  it('accepts every action and check in the vocabulary', () => {
    const steps = [
      { action: 'goto', path: '/' },
      { action: 'expect', check: 'visible', target: { role: 'region', name: 'From your library', exact: true } },
      { action: 'click', target: { css: "a[href^='/notifications#']", nth: 0, within: { role: 'region', name: 'x' } } },
      { action: 'type', target: { label: 'Search' }, text: 'valley' },
      { action: 'press', key: 'Escape' },
      { action: 'press', key: 'Shift+Tab', target: { testId: 'row' } },
      { action: 'waitForText', text: 'Welcome', timeoutMs: 5000 },
      { action: 'back' },
      { action: 'forward' },
      { action: 'scroll', to: 'bottom' },
      { action: 'scroll', y: 300 },
      { action: 'scroll', target: { text: 'Past shows' } },
      { action: 'saveScroll', as: 'inbox' },
      { action: 'wait', ms: 200 },
      { action: 'screenshot', name: 'arrival-open' },
      { action: 'expect', check: 'url', path: '/notifications', hashMatches: '^#notification-\\d+$' },
      { action: 'expect', check: 'text', target: { role: 'heading', name: 'Library' }, contains: 'Lib' },
      { action: 'expect', check: 'attribute', target: { role: 'button', nameMatches: '^\\[Show ' }, name: 'aria-expanded', equals: 'true' },
      { action: 'expect', check: 'attribute', target: { role: 'button', name: 'x' }, name: 'disabled', missing: true },
      { action: 'expect', check: 'focused', target: { role: 'listitem', has: { role: 'button', name: 'x' } } },
      { action: 'expect', check: 'count', target: { role: 'listitem' }, min: 1, max: 5 },
      { action: 'expect', check: 'scroll', equalsSaved: 'inbox', tolerance: 4 },
      { action: 'expect', check: 'absent', target: { text: 'Access Denied' } },
    ]
    const result = parse(steps)
    expect(result.problems).toEqual([])
    expect(result.steps).toHaveLength(steps.length)
    for (const step of result.steps!) expect(describeStep(step)).toBeTruthy()
  })

  it.each([
    ['an unknown action', [{ action: 'hover', target: { text: 'x' } }]],
    ['a misspelt key, which would otherwise be ignored', [{ action: 'goto', path: '/', timeout: 5 }]],
    ['a target with two selectors', [{ action: 'click', target: { text: 'a', css: 'b' } }]],
    ['a target with no selector', [{ action: 'click', target: { nth: 1 } }]],
    ['a name without a role', [{ action: 'click', target: { text: 'a', name: 'b' } }]],
    ['an unknown ARIA role', [{ action: 'click', target: { role: 'buton', name: 'x' } }]],
    ['a pattern that matches anything', [{ action: 'goto', path: '/' }, { action: 'expect', check: 'url', pathMatches: '.*' }]],
    ['a pattern that does not compile', [{ action: 'click', target: { textMatches: '([' } }]],
    ['a url check with nothing to check', [{ action: 'goto', path: '/' }, { action: 'expect', check: 'url' }]],
    ['a text check with two expectations', [{ action: 'expect', check: 'text', target: { text: 'a' }, equals: 'a', contains: 'a' }]],
    ['an empty contains', [{ action: 'expect', check: 'text', target: { text: 'a' }, contains: '' }]],
    ['a timeout over a minute', [{ action: 'goto', path: '/', timeoutMs: 120000 }]],
    ['a path that is not site-relative', [{ action: 'goto', path: 'https://www.psychichomily.com/' }]],
    ['a screenshot name with a slash', [{ action: 'screenshot', name: '../x' }]],
    ['a key with spaces', [{ action: 'press', key: 'Escape now' }]],
    ['an empty list', []],
  ])('rejects %s', (_, steps) => {
    expect(parse(steps).steps).toBeUndefined()
    expect(parse(steps).problems.length).toBeGreaterThan(0)
  })
})

describe('vacuous checks', () => {
  const valid = (steps: unknown[]) => StepListSchema.parse(steps) as Step[]

  it('refuses an absent check with no positive check before it on the same page', () => {
    const steps = valid([
      { action: 'goto', path: '/admin' },
      { action: 'expect', check: 'absent', target: { text: 'Admin Console' } },
    ])
    expect(sequenceProblems(steps, 'x')).toHaveLength(1)
  })

  it('accepts it after a positive check, and resets on navigation', () => {
    const steps = valid([
      { action: 'goto', path: '/admin' },
      { action: 'expect', check: 'visible', target: { role: 'main' } },
      { action: 'expect', check: 'absent', target: { text: 'Admin Console' } },
      { action: 'back' },
      { action: 'expect', check: 'count', target: { text: 'x' }, equals: 0 },
    ])
    const problems = sequenceProblems(steps, 'x')
    expect(problems).toHaveLength(1)
    expect(problems[0]).toMatch(/step 5/)
  })

  it('does not let a url or scroll check vouch for the page: both hold before content renders', () => {
    const steps = valid([
      { action: 'goto', path: '/admin' },
      { action: 'expect', check: 'url', path: '/admin' },
      { action: 'expect', check: 'scroll', y: 0 },
      { action: 'expect', check: 'absent', target: { text: 'Access Denied' } },
    ])
    expect(sequenceProblems(steps, 'x')).toHaveLength(1)
    expect(hasPositiveCheck(steps)).toBe(false)
  })

  it('treats a click as a possible change of page', () => {
    const steps = valid([
      { action: 'goto', path: '/' },
      { action: 'expect', check: 'visible', target: { role: 'main' } },
      { action: 'click', target: { role: 'button', name: 'Unfollow' } },
      { action: 'expect', check: 'absent', target: { role: 'button', name: 'Unfollow' } },
    ])
    expect(sequenceProblems(steps, 'x')[0]).toMatch(/step 4/)
  })

  it('refuses text with no visible character, which matches almost anything', () => {
    expect(parse([{ action: 'waitForText', text: '   ' }]).steps).toBeUndefined()
    expect(parse([{ action: 'expect', check: 'text', target: { text: 'a' }, equals: '' }]).steps).toBeUndefined()
  })

  it('treats a count that may be zero as negative and one that needs a match as positive', () => {
    const negative = valid([{ action: 'expect', check: 'count', target: { text: 'x' }, max: 3 }])
    const positive = valid([{ action: 'expect', check: 'count', target: { text: 'x' }, min: 1 }])
    expect(hasPositiveCheck(negative)).toBe(false)
    expect(hasPositiveCheck(positive)).toBe(true)
  })

  it('refuses a scroll check against a value never saved', () => {
    const steps = valid([
      { action: 'goto', path: '/' },
      { action: 'expect', check: 'scroll', equalsSaved: 'inbox' },
    ])
    expect(sequenceProblems(steps, 'x')[0]).toMatch(/never saved/)
  })

  it('refuses a screenshot name used twice', () => {
    const steps = valid([
      { action: 'screenshot', name: 'a' },
      { action: 'screenshot', name: 'a' },
    ])
    expect(sequenceProblems(steps, 'x')[0]).toMatch(/twice/)
  })
})
