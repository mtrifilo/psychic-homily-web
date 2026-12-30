import { afterEach, describe, expect, it, vi } from 'vitest'
import { NextRequest } from 'next/server'
import { config, proxy } from './proxy'

const LINK = 'http://localhost:3000/unsubscribe/show-reminders?uid=7&sig=ab12'

afterEach(() => {
  vi.restoreAllMocks()
})

/**
 * Show-reminder emails delivered before their link named the API host carry
 * this site's address, where the GET is a page.
 */
describe('proxy: the old show-reminders unsubscribe address', () => {
  it("passes a mail app's one-click POST on to the API and returns its answer", async () => {
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockImplementation(async () => Response.json({ unsubscribed: false }, { status: 403 }))

    const answer = await proxy(
      new NextRequest(LINK, {
        method: 'POST',
        headers: { 'content-type': 'application/x-www-form-urlencoded' },
        body: 'List-Unsubscribe=One-Click',
      })
    )

    const [target, init] = fetchMock.mock.calls[0]
    expect(String(target)).toBe('http://localhost:8080/unsubscribe/show-reminders?uid=7&sig=ab12')
    expect(init).toMatchObject({ method: 'POST', body: 'List-Unsubscribe=One-Click' })
    expect(answer.status).toBe(403)
    expect(await answer.json()).toEqual({ unsubscribed: false })
  })

  it('leaves the page alone', async () => {
    const answer = await proxy(new NextRequest(LINK))
    expect(answer.headers.get('x-middleware-next')).toBe('1')
  })

  it('is matched only for a request that carries a body', () => {
    expect(config.matcher).toContainEqual({
      source: '/unsubscribe/show-reminders',
      has: [{ type: 'header', key: 'content-type' }],
    })
  })
})
