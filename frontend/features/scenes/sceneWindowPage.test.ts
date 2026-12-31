import { beforeEach, describe, expect, it, vi } from 'vitest'

const { fetchSceneWeekChain } = vi.hoisted(() => ({ fetchSceneWeekChain: vi.fn() }))
vi.mock('./sceneWindowApi', () => ({ fetchSceneWeekChain }))

import type { SceneWeekDay, SceneWeekResponse } from './sceneWeek'
import { buildSceneWindowMetadata, getSceneWindow } from './sceneWindowPage'

/**
 * Where each window's bounds are actually decided.
 *
 * These are the assertions that can catch an off-by-one-day fault, which is the
 * only class of bug on this surface that renders confidently and is wrong: the
 * page still lists real shows under real headings, just for the wrong nights.
 * The clock is pinned and the timezone is fixed, because the answer depends on
 * BOTH and a test that let either float would pass in one hemisphere.
 */

function day(date: string, n = 0): SceneWeekDay {
  return {
    date,
    shows: Array.from({ length: n }, (_, i) => ({ id: `${date}-${i}` })),
  } as unknown as SceneWeekDay
}

/** Seven Monday-anchored days from `monday`, with per-date show counts. */
function week(monday: string, counts: Record<string, number> = {}): SceneWeekResponse {
  const start = new Date(`${monday}T00:00:00`)
  const days = Array.from({ length: 7 }, (_, i) => {
    const d = new Date(start)
    d.setDate(d.getDate() + i)
    const iso = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(
      d.getDate()
    ).padStart(2, '0')}`
    return day(iso, counts[iso] ?? 0)
  })
  return {
    slug: 'phoenix-az',
    scene_name: 'Phoenix, AZ',
    city: 'Phoenix',
    state: 'AZ',
    timezone: 'America/Phoenix',
    days,
    tracked_venues: [{ name: 'Valley Bar', slug: 'valley-bar' }],
  } as unknown as SceneWeekResponse
}

/**
 * 19:00 in Phoenix on the stated date — showtime, and well clear of both the
 * midnight and the 6am boundary.
 *
 * The offset is written into the literal rather than expressed as a UTC hour.
 * `2026-08-23T02:00:00Z` is the EVENING OF THE 22nd in Phoenix, so spelling
 * these as UTC makes every fixture silently one day early — which is the exact
 * fault class these tests exist to catch, and it caught this helper first.
 */
function phoenixEvening(date: string): Date {
  return new Date(`${date}T19:00:00-07:00`)
}

const dates = (days: SceneWeekDay[]) => days.map(d => d.date)

beforeEach(() => {
  vi.clearAllMocks()
})

describe('getSceneWindow — this-weekend', () => {
  // 2026-08-17 is a Monday; the weekend it anchors is Aug 21/22/23.
  it('serves Friday, Saturday and Sunday when viewed midweek', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17', { '2026-08-21': 2 })])

    // Tuesday evening in Phoenix.
    const data = await getSceneWindow('phoenix-az', 'this-weekend', phoenixEvening('2026-08-19'))

    expect(dates(data!.days)).toEqual(['2026-08-21', '2026-08-22', '2026-08-23'])
    expect(data!.rendered).toBe(2)
  })

  // A weekend page renders its quiet nights, unlike the four-week window:
  // three bare rules is what tells a reader we checked.
  it('keeps empty weekend nights rather than dropping them', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17')])

    const data = await getSceneWindow('phoenix-az', 'this-weekend', phoenixEvening('2026-08-19'))

    expect(dates(data!.days)).toHaveLength(3)
    expect(data!.rendered).toBe(0)
  })

  // The nights already behind the reader are not "this weekend".
  it('leaves a Sunday viewer only Sunday', async () => {
    fetchSceneWeekChain.mockResolvedValue([
      week('2026-08-17', { '2026-08-21': 3, '2026-08-23': 1 }),
    ])

    const data = await getSceneWindow('phoenix-az', 'this-weekend', phoenixEvening('2026-08-23'))

    expect(dates(data!.days)).toEqual(['2026-08-23'])
    expect(data!.rendered).toBe(1)
  })

  // The 6am night boundary, mirrored from the backend: at 01:00 Saturday the
  // night in progress is still FRIDAY, so Friday must not drop out from under
  // a reader who is out at the show.
  it('still counts Friday at 01:00 on Saturday', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17', { '2026-08-21': 2 })])

    // 01:00 Saturday in Phoenix = 08:00 UTC Saturday.
    const data = await getSceneWindow(
      'phoenix-az',
      'this-weekend',
      new Date('2026-08-22T08:00:00Z')
    )

    expect(dates(data!.days)).toEqual(['2026-08-21', '2026-08-22', '2026-08-23'])
  })

  it('asks for exactly one week payload', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17')])
    await getSceneWindow('phoenix-az', 'this-weekend', phoenixEvening('2026-08-18'))
    expect(fetchSceneWeekChain).toHaveBeenCalledWith('phoenix-az', 1)
  })
})

describe('getSceneWindow — next-4-weeks', () => {
  // FIVE payloads, not four: four Monday-anchored weeks only reach 28 days
  // ahead when today is Monday.
  it('asks for five week payloads', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17')])
    await getSceneWindow('phoenix-az', 'next-4-weeks', phoenixEvening('2026-08-19'))
    expect(fetchSceneWeekChain).toHaveBeenCalledWith('phoenix-az', 5)
  })

  // The window ROLLS from tonight. A Monday-anchored four weeks would spend the
  // first days of the list on nights that already happened.
  it('drops nights before tonight and reaches 28 days ahead', async () => {
    fetchSceneWeekChain.mockResolvedValue([
      // Wednesday is "tonight"; Monday and Tuesday are behind it.
      week('2026-08-17', { '2026-08-17': 1, '2026-08-19': 1 }),
      week('2026-08-24'),
      week('2026-08-31'),
      week('2026-09-07'),
      // Sep 15 is 28 days after Aug 19 — one past the window's last night.
      week('2026-09-14', { '2026-09-15': 1, '2026-09-16': 1 }),
    ])

    const data = await getSceneWindow(
      'phoenix-az',
      'next-4-weeks',
      phoenixEvening('2026-08-19')
    )

    // Only dates that can answer are listed, so the past Monday is gone and so
    // is the night beyond the 28th day.
    expect(dates(data!.days)).toEqual(['2026-08-19', '2026-09-15'])
    expect(data!.rendered).toBe(2)
  })

  // 28 headings mostly reading `0` would bury the nights that have something.
  it('lists only nights that have shows', async () => {
    fetchSceneWeekChain.mockResolvedValue([
      week('2026-08-17', { '2026-08-20': 2 }),
      week('2026-08-24'),
      week('2026-08-31'),
      week('2026-09-07'),
      week('2026-09-14'),
    ])

    const data = await getSceneWindow(
      'phoenix-az',
      'next-4-weeks',
      phoenixEvening('2026-08-19')
    )

    expect(dates(data!.days)).toEqual(['2026-08-20'])
  })

  it('offers nothing wider, being the widest window in the family', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17')])
    const data = await getSceneWindow(
      'phoenix-az',
      'next-4-weeks',
      phoenixEvening('2026-08-19')
    )
    expect(data!.widerWindow).toBeNull()
  })
})

describe('getSceneWindow — failure', () => {
  // The case that must reach `notFound()` rather than rendering an empty city.
  it('is null when the scene has no week to serve', async () => {
    fetchSceneWeekChain.mockResolvedValue(null)
    expect(
      await getSceneWindow('nope-zz', 'this-weekend', phoenixEvening('2026-08-19'))
    ).toBeNull()
  })
})

describe('buildSceneWindowMetadata', () => {
  // Each rolling window is its OWN canonical. Pointing two windows at one URL
  // is exactly the collapse this ticket exists to undo.
  it('canonicalises each window to its own segment', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17', { '2026-08-21': 1 })])
    const meta = await buildSceneWindowMetadata(
      'phoenix-az',
      'this-weekend',
      phoenixEvening('2026-08-19')
    )
    expect(meta.alternates?.canonical).toBe(
      'https://psychichomily.com/scenes/phoenix-az/this-weekend'
    )

    const fourWeeks = await buildSceneWindowMetadata(
      'phoenix-az',
      'next-4-weeks',
      phoenixEvening('2026-08-19')
    )
    expect(fourWeeks.alternates?.canonical).toBe(
      'https://psychichomily.com/scenes/phoenix-az/next-4-weeks'
    )
  })

  it('leaves both windows indexable', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17')])
    for (const window of ['this-weekend', 'next-4-weeks'] as const) {
      const meta = await buildSceneWindowMetadata(
        'phoenix-az',
        window,
        phoenixEvening('2026-08-19')
      )
      expect(meta.robots).toBeUndefined()
    }
  })

  it('states an honest zero rather than claiming the city is quiet', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17')])
    const meta = await buildSceneWindowMetadata(
      'phoenix-az',
      'this-weekend',
      phoenixEvening('2026-08-19')
    )
    expect(meta.description).toBe(
      'Live shows in Phoenix this weekend: no shows at the Phoenix rooms we track.'
    )
  })

  // The snippet opens with the title phrase, the words the reader searched
  // for, and the count follows it.
  it('opens the description with the title phrase, then the count', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17', { '2026-08-21': 1, '2026-08-22': 2 })])

    const weekend = await buildSceneWindowMetadata(
      'phoenix-az',
      'this-weekend',
      phoenixEvening('2026-08-19')
    )
    expect(weekend.description).toBe(
      'Live shows in Phoenix this weekend: 3 shows at the Phoenix rooms we track.'
    )

    const fourWeeks = await buildSceneWindowMetadata(
      'phoenix-az',
      'next-4-weeks',
      phoenixEvening('2026-08-19')
    )
    expect(fourWeeks.description).toBe(
      'Live shows in Phoenix in the next 4 weeks: 3 shows at the Phoenix rooms we track.'
    )
  })

  // The title's SOURCE, which the pure title rule's own table cannot see: this
  // builder used to name the scene (`Phoenix, AZ`) and now names the city, so a
  // reverted argument would publish "Phoenix, AZ in Phoenix" with every test in
  // the rule's table still green.
  it('titles the window by the family rule, from the city', async () => {
    fetchSceneWeekChain.mockResolvedValue([week('2026-08-17', { '2026-08-21': 1 })])

    const weekend = await buildSceneWindowMetadata(
      'phoenix-az',
      'this-weekend',
      phoenixEvening('2026-08-19')
    )
    expect(weekend.title).toBe('Live shows in Phoenix this weekend')

    const fourWeeks = await buildSceneWindowMetadata(
      'phoenix-az',
      'next-4-weeks',
      phoenixEvening('2026-08-19')
    )
    expect(fourWeeks.title).toBe('Live shows in Phoenix in the next 4 weeks')
  })

  it('noindexes a scene that does not resolve', async () => {
    fetchSceneWeekChain.mockResolvedValue(null)
    const meta = await buildSceneWindowMetadata(
      'nope-zz',
      'next-4-weeks',
      phoenixEvening('2026-08-19')
    )
    expect(meta.robots).toEqual({ index: false, follow: false })
  })
})

describe('buildSceneWindowMetadata share image', () => {
  /** The week payload the backend answers with, under the key it names. */
  function payload(isoWeek: string, monday: string, over: Partial<SceneWeekResponse> = {}) {
    return { ...week(monday), iso_week: isoWeek, ...over }
  }

  async function weekendShare(current: SceneWeekResponse, now: Date) {
    fetchSceneWeekChain.mockResolvedValue([current])
    const slug = current.slug
    const meta = await buildSceneWindowMetadata(slug, 'this-weekend', now)
    const data = await getSceneWindow(slug, 'this-weekend', now)
    const images = meta.openGraph?.images
    return {
      meta,
      shown: dates(data!.days),
      image: (Array.isArray(images) ? images[0] : images) as { url: string } | undefined,
    }
  }

  const cardUrl = (slug: string, isoWeek: string) =>
    `https://psychichomily.com/scenes/${slug}/${isoWeek}/opengraph-image`

  it('points the weekend at the dated card of its week, fully described', async () => {
    const { meta, image } = await weekendShare(
      payload('2026-W34', '2026-08-17'),
      phoenixEvening('2026-08-19')
    )

    expect(image).toEqual({
      url: cardUrl('phoenix-az', '2026-W34'),
      width: 1200,
      height: 630,
      type: 'image/png',
      alt: 'Weekly show listing: city, dates, show count, and the rooms we track',
    })
    // Next copies the openGraph image across only while Twitter has none.
    expect(meta.twitter).not.toHaveProperty('images')
    // The page's own URL: no dated page describes one weekend.
    expect(meta.openGraph?.url).toBe('https://psychichomily.com/scenes/phoenix-az/this-weekend')
  })

  // Every case pins the nights the page LISTS beside the card's week, because
  // the fault to catch is the two naming different weekends.
  it.each([
    {
      name: 'late Sunday evening, still this week',
      current: payload('2026-W34', '2026-08-17'),
      now: '2026-08-23T23:30:00-07:00',
      shown: ['2026-08-23'],
    },
    {
      // The night boundary still says Sunday; the backend and the page do not.
      name: 'Monday 01:30, already the new week',
      current: payload('2026-W35', '2026-08-24'),
      now: '2026-08-24T01:30:00-07:00',
      shown: ['2026-08-28', '2026-08-29', '2026-08-30'],
    },
    {
      // Jan 1 to 3 2027 closes week 53 of 2026.
      name: 'a January weekend that belongs to the old ISO year',
      current: payload('2026-W53', '2026-12-28'),
      now: '2027-01-01T19:00:00-07:00',
      shown: ['2027-01-01', '2027-01-02', '2027-01-03'],
    },
    {
      name: 'the first Monday of the new ISO year',
      current: payload('2027-W01', '2027-01-04'),
      now: '2027-01-04T01:30:00-07:00',
      shown: ['2027-01-08', '2027-01-09', '2027-01-10'],
    },
    {
      // Monday morning in Sydney is still Sunday in UTC and in the Americas.
      name: 'a scene east of UTC that has turned over first',
      current: payload('2027-W01', '2027-01-04', {
        slug: 'sydney-nsw',
        city: 'Sydney',
        state: 'NSW',
        timezone: 'Australia/Sydney',
      }),
      now: '2027-01-04T08:00:00+11:00',
      shown: ['2027-01-08', '2027-01-09', '2027-01-10'],
    },
  ])('$name', async ({ current, now, shown }) => {
    const result = await weekendShare(current, new Date(now))

    expect(result.shown).toEqual(shown)
    expect(result.image?.url).toBe(cardUrl(current.slug, current.iso_week))
  })

  // The data cache serves the old body once while it refreshes, so the first
  // request on a Monday morning can still hold the week that just ended.
  it('falls back to the site-wide image when the payload is a week that has ended', async () => {
    const { image, shown } = await weekendShare(
      payload('2026-W34', '2026-08-17'),
      new Date('2026-08-24T10:00:00-07:00')
    )

    expect(shown).toEqual([])
    expect(image?.url).toBe('/og-image.jpg')
  })

  // Four weeks span several cards, and any one of them would misdescribe it.
  it('leaves the four-week window without a card', async () => {
    fetchSceneWeekChain.mockResolvedValue([payload('2026-W34', '2026-08-17')])
    const meta = await buildSceneWindowMetadata(
      'phoenix-az',
      'next-4-weeks',
      phoenixEvening('2026-08-19')
    )
    expect(meta.openGraph).not.toHaveProperty('images')
  })
})
