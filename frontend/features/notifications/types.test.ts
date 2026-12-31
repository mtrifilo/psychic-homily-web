import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import {
  NOTIFICATION_ENTITY_COMMENT_REPLY,
  NOTIFICATION_ENTITY_COMMENT_MENTION,
  NOTIFICATION_ENTITY_REQUEST_FULFILLMENT_PROPOSED,
  NOTIFICATION_ENTITY_ARTIST_SHOW_ALERT,
  NOTIFICATION_ENTITY_VENUE_SHOW_ALERT,
  NOTIFICATION_ENTITY_ARTIST_RELEASE_DIGEST,
  isArtistReleaseDigestNotification,
  isArtistShowAlertNotification,
  isVenueShowAlertNotification,
  isCommentNotification,
  isRequestNotification,
  NOTIFY_ENTITY_TYPES,
  formatTimeAgo,
  getFilterSummary,
  toAppPath,
  normalizeNotificationDeepLinks,
  arrivalNotificationId,
  notificationArrivalHref,
  type NotificationLogEntry,
  type NotificationFilter,
} from './types'

function logEntry(overrides: Partial<NotificationLogEntry> = {}): NotificationLogEntry {
  return {
    id: 1,
    entity_type: 'show',
    entity_id: 10,
    channel: 'email',
    sent_at: '2026-05-19T12:00:00Z',
    ...overrides,
  }
}

function filter(overrides: Partial<NotificationFilter> = {}): NotificationFilter {
  return {
    id: 1,
    name: 'My filter',
    source: 'user',
    is_active: true,
    notify_email: true,
    notify_in_app: false,
    notify_push: false,
    match_count: 0,
    created_at: '2026-05-19T12:00:00Z',
    updated_at: '2026-05-19T12:00:00Z',
    ...overrides,
  }
}

describe('notification entity constants', () => {
  it('exposes the two PSY-595 comment row types', () => {
    expect(NOTIFICATION_ENTITY_COMMENT_REPLY).toBe('comment_reply')
    expect(NOTIFICATION_ENTITY_COMMENT_MENTION).toBe('comment_mention')
  })

  it('exposes the PSY-890 request-fulfillment row type', () => {
    expect(NOTIFICATION_ENTITY_REQUEST_FULFILLMENT_PROPOSED).toBe(
      'request_fulfillment_proposed'
    )
  })

  it('exposes the PSY-1896 artist show-alert row type', () => {
    expect(NOTIFICATION_ENTITY_ARTIST_SHOW_ALERT).toBe('artist_show_alert')
  })

  it('exposes the PSY-1895 venue show-alert row type', () => {
    expect(NOTIFICATION_ENTITY_VENUE_SHOW_ALERT).toBe('venue_show_alert')
  })

  it('exposes the artist release-digest row type', () => {
    expect(NOTIFICATION_ENTITY_ARTIST_RELEASE_DIGEST).toBe('artist_release_digest')
  })

  it('lists the quick-create entity types', () => {
    expect(NOTIFY_ENTITY_TYPES).toEqual(['artist', 'venue', 'label', 'tag'])
  })
})

describe('isArtistShowAlertNotification', () => {
  it('returns true for an artist_show_alert row', () => {
    expect(
      isArtistShowAlertNotification(logEntry({ entity_type: 'artist_show_alert' }))
    ).toBe(true)
  })

  it('returns false for the generic show row it must not be confused with', () => {
    expect(isArtistShowAlertNotification(logEntry({ entity_type: 'show' }))).toBe(
      false
    )
  })

  it('is disjoint from the comment and request predicates', () => {
    const alert = logEntry({ entity_type: 'artist_show_alert' })
    expect(isCommentNotification(alert)).toBe(false)
    expect(isRequestNotification(alert)).toBe(false)
  })
})

describe('isArtistReleaseDigestNotification', () => {
  it('returns true for an artist_release_digest row', () => {
    expect(
      isArtistReleaseDigestNotification(
        logEntry({ entity_type: 'artist_release_digest' })
      )
    ).toBe(true)
  })

  // A digest's entity_id is the reader's USER id; matching it in either show
  // alert branch would build a show or venue link from a user id.
  it('is disjoint from the show-alert predicates', () => {
    const digest = logEntry({ entity_type: 'artist_release_digest' })
    expect(isArtistShowAlertNotification(digest)).toBe(false)
    expect(isVenueShowAlertNotification(digest)).toBe(false)
    expect(
      isArtistReleaseDigestNotification(logEntry({ entity_type: 'artist_show_alert' }))
    ).toBe(false)
  })
})

describe('isVenueShowAlertNotification', () => {
  it('returns true for a venue_show_alert row', () => {
    expect(
      isVenueShowAlertNotification(logEntry({ entity_type: 'venue_show_alert' }))
    ).toBe(true)
  })

  // The two alert types carry DIFFERENT id shapes: an artist alert's entity_id
  // is a show id, a venue alert's is a venue id. A predicate that matched both
  // would render one through the other's branch and build a link from the wrong
  // kind of id.
  it('is disjoint from the artist show-alert predicate', () => {
    const venue = logEntry({ entity_type: 'venue_show_alert' })
    const artist = logEntry({ entity_type: 'artist_show_alert' })
    expect(isArtistShowAlertNotification(venue)).toBe(false)
    expect(isVenueShowAlertNotification(artist)).toBe(false)
  })

  it('returns false for the generic show and venue rows', () => {
    expect(isVenueShowAlertNotification(logEntry({ entity_type: 'show' }))).toBe(
      false
    )
    expect(
      isVenueShowAlertNotification(logEntry({ entity_type: 'venue' }))
    ).toBe(false)
  })
})

describe('isCommentNotification', () => {
  it('returns true for a comment_reply row', () => {
    expect(
      isCommentNotification(logEntry({ entity_type: 'comment_reply' }))
    ).toBe(true)
  })

  it('returns true for a comment_mention row', () => {
    expect(
      isCommentNotification(logEntry({ entity_type: 'comment_mention' }))
    ).toBe(true)
  })

  it('returns false for a show-filter row', () => {
    expect(isCommentNotification(logEntry({ entity_type: 'show' }))).toBe(false)
  })

  it('returns false for an unrelated entity type', () => {
    expect(isCommentNotification(logEntry({ entity_type: 'venue' }))).toBe(
      false
    )
  })

  it('returns false for a request-fulfillment row', () => {
    expect(
      isCommentNotification(
        logEntry({ entity_type: 'request_fulfillment_proposed' })
      )
    ).toBe(false)
  })
})

describe('isRequestNotification', () => {
  it('returns true for a request_fulfillment_proposed row', () => {
    expect(
      isRequestNotification(
        logEntry({ entity_type: 'request_fulfillment_proposed' })
      )
    ).toBe(true)
  })

  it('returns false for a comment row', () => {
    expect(
      isRequestNotification(logEntry({ entity_type: 'comment_reply' }))
    ).toBe(false)
  })

  it('returns false for a show-filter row', () => {
    expect(isRequestNotification(logEntry({ entity_type: 'show' }))).toBe(false)
  })
})

describe('toAppPath', () => {
  it.each([
    window.location.origin,
    'https://psychichomily.com',
    'https://www.psychichomily.com',
  ])('keeps the path, search and hash of a link built with %s', origin => {
    expect(toAppPath(`${origin}/shows/the-show?tab=comments#comment-9`)).toBe(
      '/shows/the-show?tab=comments#comment-9'
    )
  })

  it('passes through relative and malformed URLs', () => {
    expect(toAppPath('/requests')).toBe('/requests')
    expect(toAppPath('http://')).toBe('http://')
  })
})

describe('normalizeNotificationDeepLinks', () => {
  // Not the origin the tests run at, as in production: the backend builds
  // links with www and the site is served without it.
  const SITE = 'https://www.psychichomily.com'

  // A link that keeps its origin is a full page load when clicked, which
  // cancels the mark-read POST fired from the same click.
  it.each([
    ['comment_url', '/venues/v#comment-3'],
    ['request_url', '/requests/4'],
    ['alert_show_url', '/shows/oneida-valley-bar'],
    ['alert_venue_url', '/venues/valley-bar#added-2026-12-31'],
    ['alert_release_url', '/releases/gnosis'],
  ] as const)('makes %s an app path', (field, path) => {
    const row = logEntry({ [field]: `${SITE}${path}` })
    expect(normalizeNotificationDeepLinks(row)[field]).toBe(path)
  })

  it('makes every show link in a venue alert list an app path', () => {
    const entry = logEntry({
      entity_type: 'venue_show_alert',
      alert_shows: [
        {
          id: 1,
          title: 'Oneida',
          event_date: '2027-01-28T03:00:00Z',
          url: `${SITE}/shows/oneida`,
        },
        {
          id: 2,
          title: 'Kinski',
          event_date: '2027-01-29T03:00:00Z',
          url: `${SITE}/shows/kinski`,
        },
      ],
    })
    const shows = normalizeNotificationDeepLinks(entry).alert_shows
    expect(shows?.map(s => s.url)).toEqual(['/shows/oneida', '/shows/kinski'])
    // The entry it was given is left as it was.
    expect(entry.alert_shows?.[0].url).toBe(`${SITE}/shows/oneida`)
  })

  it('returns the same entry when no link needs rewriting', () => {
    const untouched = logEntry({
      entity_type: 'venue_show_alert',
      alert_venue_url: '/venues/valley-bar',
      alert_shows: [
        { id: 1, title: 'Oneida', event_date: '2027-01-28T03:00:00Z', url: '/shows/oneida' },
      ],
    })
    expect(normalizeNotificationDeepLinks(untouched)).toBe(untouched)
  })
})

describe('notification arrival links', () => {
  it('names the row in a fragment of the Notifications page', () => {
    expect(notificationArrivalHref(42)).toBe('/notifications#notification-42')
  })

  it('reads the row back from that fragment', () => {
    expect(arrivalNotificationId(new URL(notificationArrivalHref(42), 'https://x.test').hash)).toBe(42)
  })

  it.each(['', '#', '#notification-', '#notification-4x', '#comment-42', '#notification-1e3'])(
    'reads no row from %j',
    hash => {
      expect(arrivalNotificationId(hash)).toBeNull()
    }
  )
})

describe('formatTimeAgo', () => {
  // Compares against Date.now(); pin the clock for deterministic strings.
  const NOW = new Date('2026-05-19T12:00:00Z')

  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(NOW)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  const SECOND = 1000
  const MINUTE = 60 * SECOND
  const HOUR = 60 * MINUTE
  const DAY = 24 * HOUR
  const WEEK = 7 * DAY

  function ago(ms: number): string {
    return formatTimeAgo(new Date(NOW.getTime() - ms).toISOString())
  }

  // Smoke test — full behavior is covered in lib/formatTimeAgo.test.ts. The
  // notifications module re-exports the shared helper (PSY-780); these cases
  // pin the integration so a future divergence is caught here too.
  it('returns "just now" under a minute', () => {
    expect(ago(30 * SECOND)).toBe('just now')
  })

  it('pluralizes weeks', () => {
    expect(ago(3 * WEEK)).toBe('3 weeks ago')
  })

  it('rolls over to months at 35 days (PSY-780 consolidation)', () => {
    // Previously the notifications copy dropped to an absolute date at 5 weeks;
    // the consolidated helper renders "1 month ago" at 35 days, matching the
    // requests-feature behavior.
    expect(ago(35 * DAY)).toBe('1 month ago')
  })
})

describe('getFilterSummary', () => {
  it('returns "No criteria set" for an empty filter', () => {
    expect(getFilterSummary(filter())).toBe('No criteria set')
  })

  it('singularizes a single artist', () => {
    expect(getFilterSummary(filter({ artist_ids: [1] }))).toBe('1 artist')
  })

  it('pluralizes multiple of each entity', () => {
    expect(
      getFilterSummary(
        filter({ artist_ids: [1, 2], venue_ids: [3, 4, 5], label_ids: [6, 7] })
      )
    ).toBe('2 artists / 3 venues / 2 labels')
  })

  it('describes included and excluded tags', () => {
    expect(
      getFilterSummary(filter({ tag_ids: [1], exclude_tag_ids: [2, 3] }))
    ).toBe('1 tag / excluding 2 tags')
  })

  it('joins multiple cities with semicolons', () => {
    expect(
      getFilterSummary(
        filter({
          cities: [
            { city: 'Phoenix', state: 'AZ' },
            { city: 'Austin', state: 'TX' },
          ],
        })
      )
    ).toBe('Phoenix, AZ; Austin, TX')
  })

  it('renders "free only" when the price cap is zero', () => {
    expect(getFilterSummary(filter({ price_max_cents: 0 }))).toBe('free only')
  })

  it('formats a non-zero price cap as whole dollars', () => {
    expect(getFilterSummary(filter({ price_max_cents: 2500 }))).toBe('max $25')
  })

  it('treats null/empty arrays as unset criteria', () => {
    expect(
      getFilterSummary(
        filter({ artist_ids: [], venue_ids: null, price_max_cents: null })
      )
    ).toBe('No criteria set')
  })
})
