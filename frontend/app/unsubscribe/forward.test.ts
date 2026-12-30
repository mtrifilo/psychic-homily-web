import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/api-base', () => ({ OAUTH_BACKEND_URL: 'https://api.site.test' }))

import * as commentSubscription from './comment-subscription/route'
import * as customAlert from './filter/[id]/route'
import * as mention from './mention/route'

/** The addresses emails carried while they pointed at the site. */
const addresses = [
  {
    link: '/unsubscribe/filter/42?sig=ab12',
    get: (r: Request) => customAlert.GET(r, { params: Promise.resolve({ id: '42' }) }),
    post: (r: Request) => customAlert.POST(r, { params: Promise.resolve({ id: '42' }) }),
  },
  { link: '/unsubscribe/mention?uid=7&sig=ab12', get: mention.GET, post: mention.POST },
  {
    link: '/unsubscribe/comment-subscription?uid=7&entity_type=artist&entity_id=3&sig=ab12',
    get: commentSubscription.GET,
    post: commentSubscription.POST,
  },
]

const fetchMock = vi.fn<typeof fetch>()
beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})

function oneClick(link: string) {
  return new Request(`https://site.test${link}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: 'List-Unsubscribe=One-Click',
  })
}

describe.each(addresses)('the old site address $link', ({ link, get, post }) => {
  it('sends a person to the same address on the API host', async () => {
    const answer = await get(new Request(`https://site.test${link}`))

    expect(answer.status).toBe(307)
    expect(answer.headers.get('location')).toBe(`https://api.site.test${link}`)
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it("passes a mail app's one-click POST on and returns its answer", async () => {
    fetchMock.mockResolvedValue(Response.json({ unsubscribed: true }))

    const answer = await post(oneClick(link))

    const [target, init] = fetchMock.mock.calls[0]
    expect(String(target)).toBe(`https://api.site.test${link}`)
    expect(init).toMatchObject({
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: 'List-Unsubscribe=One-Click',
    })
    expect(answer.status).toBe(200)
    expect(await answer.json()).toEqual({ unsubscribed: true })
  })

  it('reports a refusal and an unreachable API as failures', async () => {
    fetchMock.mockResolvedValueOnce(Response.json({ unsubscribed: false }, { status: 403 }))
    expect((await post(oneClick(link))).status).toBe(403)

    fetchMock.mockRejectedValueOnce(new Error('down'))
    expect((await post(oneClick(link))).status).toBe(502)
  })
})

it('keeps the target on the API host whatever the path and query say', async () => {
  const answer = await customAlert.GET(
    new Request('https://site.test/unsubscribe/filter/x?sig=1&next=https://evil.test'),
    { params: Promise.resolve({ id: '..//evil.test/@' }) }
  )
  expect(new URL(answer.headers.get('location')!).origin).toBe('https://api.site.test')
})
