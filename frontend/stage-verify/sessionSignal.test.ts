import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import type { Page } from '@playwright/test'
import { describe, expect, it } from 'vitest'
import { sessionSignal, waitForSession } from './sessionSignal'

function pageWith(counts: Record<string, number>): Page {
  return { locator: (selector: string) => ({ count: async () => counts[selector] ?? 0 }) } as unknown as Page
}

describe('session signal', () => {
  it('still matches the markup it reads (components/layout/nav/UserMenu.tsx)', () => {
    // The signal copies two strings from the app; a copy change there must
    // fail here, not on every stage run.
    const markup = readFileSync(join(__dirname, '..', 'components', 'layout', 'nav', 'UserMenu.tsx'), 'utf8')
    // The rendered attribute and the rendered link text, not a comment.
    expect(markup).toMatch(/aria-label="User menu"/)
    expect(markup).toMatch(/>\s*login \/ sign-up\s*</)
    expect(sessionSignal('user').selector).toContain('aria-label="User menu"')
    expect(sessionSignal('visitor').selector).toContain('login / sign-up')
    expect(sessionSignal('admin')).toEqual(sessionSignal('user'))
  })

  it('settles once the signal is attached', async () => {
    const page = pageWith({ [sessionSignal('user').selector]: 1 })
    expect(await waitForSession(page, 'user', 300)).toBeNull()
  })

  it('names the signal that never appeared, after a bounded wait', async () => {
    const started = Date.now()
    const message = await waitForSession(pageWith({}), 'admin', 300)
    expect(message).toContain('"User menu"')
    expect(message).toContain('did not settle as admin')
    expect(Date.now() - started).toBeLessThan(2_000)
  })

  it('does not take the visitor signal for a signed-in session', async () => {
    const page = pageWith({ [sessionSignal('visitor').selector]: 1 })
    expect(await waitForSession(page, 'user', 200)).not.toBeNull()
  })
})
