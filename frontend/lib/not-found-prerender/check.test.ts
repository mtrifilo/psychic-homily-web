import { describe, expect, it } from 'vitest'
import { notFoundPrerenderProblem } from './check'

const COMPLETE = '<html><body><header>nav</header><main>404</main><footer>links</footer></body></html>'

describe('notFoundPrerenderProblem', () => {
  it('passes a complete document', () => {
    expect(notFoundPrerenderProblem({}, COMPLETE)).toBeNull()
  })

  it.each([
    ['a shell with nothing in it', { postponed: '…' }, '<html><body><template id="B:0"></template>', 'no <header, <main, <footer'],
    ['a document with one part postponed', { postponed: '…' }, COMPLETE, 'postponed until a request'],
    ['a document without its footer', {}, COMPLETE.replace('<footer', '<div'), 'no <footer'],
  ])('refuses %s', (_what, meta, html, reason) => {
    expect(notFoundPrerenderProblem(meta, html)).toContain(reason)
  })
})
