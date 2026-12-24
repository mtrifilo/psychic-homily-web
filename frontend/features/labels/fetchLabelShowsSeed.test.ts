import { beforeEach, describe, expect, it, vi } from 'vitest'

const { captureException, captureMessage } = vi.hoisted(() => ({
  captureException: vi.fn(),
  captureMessage: vi.fn(),
}))
vi.mock('@sentry/nextjs', () => ({ captureException, captureMessage }))

import { jsonBodyResponse } from '@/lib/seo/test-helpers'
import { fetchLabelShowsSeed } from './fetchLabelShowsSeed'

const URL_ = 'http://api.test/labels/4ad/shows?near_limit=2&limit=10&offset=0'

function body(nearShows: unknown[], everywhereShows: unknown[]) {
  return {
    near: { shows: nearShows, total: 5 },
    everywhere: { shows: everywhereShows, total: 40 },
    total_shows: 45,
    total_cities: 9,
    limit: 10,
    offset: 0,
  }
}

describe('fetchLabelShowsSeed', () => {
  beforeEach(() => {
    captureException.mockReset()
    captureMessage.mockReset()
  })

  it('drops null rows from both groups, keeps the server totals, and reports the drop', async () => {
    const fetchImpl = vi
      .fn()
      .mockResolvedValue(jsonBodyResponse(body([{ id: 1 }, null], [null, { id: 2 }, null])))

    const seed = await fetchLabelShowsSeed(URL_, fetchImpl)

    expect(seed?.near).toEqual({ shows: [{ id: 1 }], total: 5 })
    expect(seed?.everywhere).toEqual({ shows: [{ id: 2 }], total: 40 })
    expect(seed?.total_shows).toBe(45)
    expect(captureMessage).toHaveBeenCalledWith(
      'label-page-shows: response contained 3 null row(s)',
      expect.objectContaining({ level: 'error' })
    )
  })

  it('reports nothing for a clean body', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(jsonBodyResponse(body([{ id: 1 }], [{ id: 2 }])))

    await expect(fetchLabelShowsSeed(URL_, fetchImpl)).resolves.toEqual(body([{ id: 1 }], [{ id: 2 }]))
    expect(captureMessage).not.toHaveBeenCalled()
  })
})
