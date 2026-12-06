import { describe, it, expect, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  EarlierDivider,
  NotificationList,
  partitionNotificationsByRead,
  useShowListChoices,
} from './NotificationList'
import type { AlertShowItem, NotificationLogEntry } from '../types'

function commentReply(overrides: Partial<NotificationLogEntry> = {}): NotificationLogEntry {
  return {
    id: 1,
    entity_type: 'comment_reply',
    entity_id: 100,
    channel: 'in_app',
    sent_at: new Date(Date.now() - 5 * 60 * 1000).toISOString(),
    read_at: null,
    commenter_name: 'alice',
    commenter_username: 'alice',
    comment_excerpt: 'this is the reply body excerpt',
    comment_url: 'https://example.com/shows/the-show#comment-100',
    comment_entity_type: 'show',
    comment_entity_id: 42,
    comment_entity_name: 'The Show',
    ...overrides,
  }
}

function commentMention(overrides: Partial<NotificationLogEntry> = {}): NotificationLogEntry {
  return {
    ...commentReply(),
    id: 2,
    entity_type: 'comment_mention',
    commenter_name: 'bob',
    commenter_username: 'bob',
    comment_excerpt: 'hey @you check this',
    ...overrides,
  }
}

function showFilter(overrides: Partial<NotificationLogEntry> = {}): NotificationLogEntry {
  return {
    id: 3,
    filter_id: 7,
    filter_name: 'My Filter',
    entity_type: 'show',
    entity_id: 200,
    channel: 'email',
    sent_at: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
    read_at: new Date().toISOString(),
    ...overrides,
  }
}

function requestFulfillment(overrides: Partial<NotificationLogEntry> = {}): NotificationLogEntry {
  return {
    id: 5,
    entity_type: 'request_fulfillment_proposed',
    entity_id: 300,
    channel: 'in_app',
    sent_at: new Date(Date.now() - 10 * 60 * 1000).toISOString(),
    read_at: null,
    request_title: 'Add Local Band XYZ',
    request_url: 'https://example.com/requests/300',
    ...overrides,
  }
}

function artistShowAlert(overrides: Partial<NotificationLogEntry> = {}): NotificationLogEntry {
  return {
    id: 6,
    entity_type: 'artist_show_alert',
    entity_id: 400,
    subject_entity_id: 55,
    channel: 'in_app',
    sent_at: new Date(Date.now() - 2 * 60 * 60 * 1000).toISOString(),
    read_at: null,
    alert_artist_name: 'Oneida',
    alert_show_title: 'Oneida at Valley Bar',
    alert_show_url: 'https://example.com/shows/oneida-valley-bar',
    ...overrides,
  }
}

function venueShowAlert(overrides: Partial<NotificationLogEntry> = {}): NotificationLogEntry {
  return {
    id: 7,
    entity_type: 'venue_show_alert',
    // A VENUE id, not a show id, and no subject_entity_id: the followed entity
    // and the row's subject are the same venue.
    entity_id: 500,
    channel: 'in_app',
    sent_at: new Date(Date.now() - 2 * 60 * 60 * 1000).toISOString(),
    read_at: null,
    alert_bucket: '2026-08-24',
    alert_venue_name: 'Valley Bar',
    alert_venue_url: 'https://example.com/venues/valley-bar',
    alert_show_count: 3,
    alert_show_summary:
      'Sat Aug 29 Oneida · Fri Sep 5 Chat Pile · Sat Sep 6 Turnstile',
    ...overrides,
  }
}

function artistReleaseDigest(
  overrides: Partial<NotificationLogEntry> = {}
): NotificationLogEntry {
  return {
    id: 8,
    entity_type: 'artist_release_digest',
    // The READER's user id: the row is coalesced over every artist they follow.
    entity_id: 1,
    channel: 'in_app',
    sent_at: new Date(Date.now() - 24 * 60 * 60 * 1000).toISOString(),
    read_at: null,
    alert_bucket: '2026-10-26',
    alert_release_count: 4,
    alert_release_artist_count: 3,
    alert_release_artists: 'Dan Deacon, Primitive Man, Russian Circles',
    ...overrides,
  }
}

describe('NotificationList', () => {
  it('renders empty state when no entries', () => {
    render(<NotificationList entries={[]} />)
    expect(screen.getByText(/all caught up/i)).toBeInTheDocument()
  })

  it('renders a comment_reply row with commenter name + excerpt + entity', () => {
    render(<NotificationList entries={[commentReply()]} />)
    expect(screen.getByText('alice')).toBeInTheDocument()
    // "replied on" is one whitespace-joined span fragment.
    expect(screen.getByText(/replied on/)).toBeInTheDocument()
    expect(screen.getByText('The Show')).toBeInTheDocument()
    expect(
      screen.getByText('this is the reply body excerpt')
    ).toBeInTheDocument()
  })

  it('renders a comment_mention row with "mentioned you" verb', () => {
    render(<NotificationList entries={[commentMention()]} />)
    expect(screen.getByText(/mentioned you on/)).toBeInTheDocument()
    expect(screen.getByText('bob')).toBeInTheDocument()
  })

  it('uses comment_url as the deep-link target for comment rows', () => {
    render(<NotificationList entries={[commentReply()]} />)
    const link = screen.getByRole('link')
    expect(link).toHaveAttribute(
      'href',
      'https://example.com/shows/the-show#comment-100'
    )
  })

  it('renders show-filter rows with filter_name', () => {
    render(<NotificationList entries={[showFilter()]} />)
    expect(screen.getByText('My Filter')).toBeInTheDocument()
    expect(screen.getByText(/new match for/i)).toBeInTheDocument()
  })

  it('renders a request_fulfillment_proposed row with title + approve/reject prompt', () => {
    render(<NotificationList entries={[requestFulfillment()]} />)
    expect(screen.getByText(/a fulfillment was proposed for/i)).toBeInTheDocument()
    expect(screen.getByText('Add Local Band XYZ')).toBeInTheDocument()
    expect(screen.getByText(/review it to approve or reject/i)).toBeInTheDocument()
  })

  it('uses request_url as the deep-link target for request rows', () => {
    render(<NotificationList entries={[requestFulfillment()]} />)
    expect(screen.getByRole('link')).toHaveAttribute(
      'href',
      'https://example.com/requests/300'
    )
  })

  it('falls back to "your request" + /requests when request fields are missing', () => {
    render(
      <NotificationList
        entries={[requestFulfillment({ request_title: undefined, request_url: undefined })]}
      />
    )
    expect(screen.getByText('your request')).toBeInTheDocument()
    expect(screen.getByRole('link')).toHaveAttribute('href', '/requests')
  })

  it('marks unread rows visually (Unread label) and read rows without', () => {
    render(
      <NotificationList entries={[commentReply(), commentReply({ id: 4, read_at: new Date().toISOString() })]} />
    )
    expect(screen.getAllByLabelText('Unread')).toHaveLength(1)
  })

  it('fires onItemClick when a row is clicked', async () => {
    const onItemClick = vi.fn()
    const entry = commentReply()
    const user = userEvent.setup()
    render(<NotificationList entries={[entry]} onItemClick={onItemClick} />)
    await user.click(screen.getByRole('link'))
    expect(onItemClick).toHaveBeenCalledWith(entry)
  })

  it('renders a [mark read] affordance on unread rows when onMarkRead is provided', async () => {
    const onMarkRead = vi.fn()
    const onItemClick = vi.fn()
    const entry = commentReply()
    const user = userEvent.setup()
    render(
      <NotificationList
        entries={[entry]}
        onItemClick={onItemClick}
        onMarkRead={onMarkRead}
      />
    )
    await user.click(screen.getByRole('button', { name: '[mark read]' }))
    expect(onMarkRead).toHaveBeenCalledWith(entry)
    // stopPropagation keeps the row's navigate-click handler out of it.
    expect(onItemClick).not.toHaveBeenCalled()
  })

  it('does not render [mark read] on read rows or without onMarkRead', () => {
    const { rerender } = render(
      <NotificationList
        entries={[commentReply({ read_at: new Date().toISOString() })]}
        onMarkRead={vi.fn()}
      />
    )
    expect(screen.queryByText('[mark read]')).not.toBeInTheDocument()
    rerender(<NotificationList entries={[commentReply()]} />)
    expect(screen.queryByText('[mark read]')).not.toBeInTheDocument()
  })

  it('dims rows when dimmed is set', () => {
    render(<NotificationList entries={[showFilter()]} dimmed />)
    expect(screen.getByRole('link')).toHaveClass('opacity-60')
  })

  it('falls back to "Someone" when commenter_name is missing', () => {
    render(
      <NotificationList
        entries={[commentReply({ commenter_name: undefined })]}
      />
    )
    expect(screen.getByText('Someone')).toBeInTheDocument()
  })

  // PSY-1896: the artist new-show alert row.
  it('names the followed artist and links the show for an artist show alert', () => {
    render(<NotificationList entries={[artistShowAlert()]} />)
    expect(screen.getByText('Oneida')).toBeInTheDocument()
    expect(screen.getByText('announced a show')).toBeInTheDocument()
    expect(screen.getByText('Oneida at Valley Bar')).toBeInTheDocument()
    expect(screen.getByRole('link')).toHaveAttribute(
      'href',
      'https://example.com/shows/oneida-valley-bar'
    )
  })

  it('degrades an artist show alert whose enrichment came back empty', () => {
    // A merged artist or a deleted show leaves the fields blank. The
    // notification still happened, so the row must stay usable rather than
    // rendering a bare entity_type linked to nowhere.
    render(
      <NotificationList
        entries={[
          artistShowAlert({
            alert_artist_name: undefined,
            alert_show_title: undefined,
            alert_show_url: undefined,
          }),
        ]}
      />
    )
    expect(screen.getByText('An artist you follow')).toBeInTheDocument()
    expect(screen.getByRole('link')).toHaveAttribute('href', '/shows')
    expect(screen.queryByText('artist_show_alert')).not.toBeInTheDocument()
  })

  it('marks an unread artist show alert read from the row affordance', async () => {
    const onMarkRead = vi.fn()
    render(
      <NotificationList entries={[artistShowAlert()]} onMarkRead={onMarkRead} />
    )
    await userEvent.click(screen.getByText('[mark read]'))
    expect(onMarkRead).toHaveBeenCalledTimes(1)
  })

  // PSY-1895: the venue new-show alert row. Coalesced, so it counts shows and
  // links the VENUE rather than any one date.
  it('names the venue, counts the shows, and links the venue', () => {
    render(<NotificationList entries={[venueShowAlert()]} />)
    expect(screen.getByText('Valley Bar')).toBeInTheDocument()
    expect(screen.getByText('added 3 new shows')).toBeInTheDocument()
    expect(
      screen.getByText(
        'Sat Aug 29 Oneida · Fri Sep 5 Chat Pile · Sat Sep 6 Turnstile'
      )
    ).toBeInTheDocument()
    expect(screen.getByRole('link')).toHaveAttribute(
      'href',
      'https://example.com/venues/valley-bar'
    )
  })

  it('singularizes a venue alert covering one show', () => {
    render(
      <NotificationList
        entries={[
          venueShowAlert({
            alert_show_count: 1,
            alert_show_summary: 'Fri Sep 5 Chat Pile',
          }),
        ]}
      />
    )
    expect(screen.getByText('added a new show')).toBeInTheDocument()
  })

  it('degrades a venue show alert whose enrichment came back empty', () => {
    // A merged or deleted venue leaves the fields blank. The notification still
    // happened, so the row stays usable rather than rendering a bare
    // entity_type linked to nowhere — and the sentence stays grammatical even
    // with no count.
    render(
      <NotificationList
        entries={[
          venueShowAlert({
            alert_venue_name: undefined,
            alert_venue_url: undefined,
            alert_show_count: undefined,
            alert_show_summary: undefined,
          }),
        ]}
      />
    )
    expect(screen.getByText('A venue you follow')).toBeInTheDocument()
    expect(screen.getByText('added a new show')).toBeInTheDocument()
    expect(screen.getByRole('link')).toHaveAttribute('href', '/venues')
    expect(screen.queryByText('venue_show_alert')).not.toBeInTheDocument()
  })

  it('counts the artists and lists them on a weekly release digest', () => {
    render(<NotificationList entries={[artistReleaseDigest()]} />)
    // Delivered after its week closes, so the row never says "this week".
    expect(screen.queryByText(/this week/i)).toBeNull()
    expect(screen.getByText('3 artists you follow')).toBeInTheDocument()
    expect(screen.getByText('added releases last week')).toBeInTheDocument()
    expect(
      screen.getByText('Dan Deacon, Primitive Man, Russian Circles')
    ).toBeInTheDocument()
    // A multi-release week has no single destination.
    expect(screen.getByRole('link')).toHaveAttribute('href', '/library')
  })

  it('links a one-release digest to the release and singularizes it', () => {
    render(
      <NotificationList
        entries={[
          artistReleaseDigest({
            alert_release_count: 1,
            alert_release_artist_count: 1,
            alert_release_artists: 'Russian Circles',
            alert_release_url: 'https://example.com/releases/gnosis',
          }),
        ]}
      />
    )
    expect(screen.getByText('1 artist you follow')).toBeInTheDocument()
    expect(screen.getByText('added a release last week')).toBeInTheDocument()
    expect(screen.getByRole('link')).toHaveAttribute(
      'href',
      'https://example.com/releases/gnosis'
    )
  })

  it('degrades a release digest whose enrichment came back empty', () => {
    render(
      <NotificationList
        entries={[
          artistReleaseDigest({
            alert_release_count: undefined,
            alert_release_artist_count: undefined,
            alert_release_artists: undefined,
          }),
        ]}
      />
    )
    // No invented count when the server could not resolve any member.
    expect(screen.getByText('Artists you follow')).toBeInTheDocument()
    expect(screen.getByText('added releases last week')).toBeInTheDocument()
    expect(screen.getByRole('link')).toHaveAttribute('href', '/library')
    expect(screen.queryByText('artist_release_digest')).not.toBeInTheDocument()
  })

  // The failure this guards is silent: entity_id on a venue alert is a VENUE
  // id, so falling through to the artist branch would build /shows/<venue id>.
  it('does not render a venue alert through the artist branch', () => {
    render(<NotificationList entries={[venueShowAlert()]} />)
    expect(screen.queryByText('announced a show')).not.toBeInTheDocument()
  })

  it('marks an unread venue show alert read from the row affordance', async () => {
    const onMarkRead = vi.fn()
    render(
      <NotificationList entries={[venueShowAlert()]} onMarkRead={onMarkRead} />
    )
    await userEvent.click(screen.getByText('[mark read]'))
    expect(onMarkRead).toHaveBeenCalledTimes(1)
  })
})

// 20:00 on Wed Jan 27 in Phoenix is 03:00 UTC on Thu Jan 28: show dates must
// read on the venue's clock.
const FIRST_SHOW_UTC = Date.UTC(2027, 0, 28, 3)
const DAY_MS = 24 * 60 * 60 * 1000

function alertShows(n: number): AlertShowItem[] {
  return Array.from({ length: n }, (_, i) => ({
    id: 1000 + i,
    title: `Show ${i + 1}`,
    event_date: new Date(FIRST_SHOW_UTC + i * DAY_MS).toISOString(),
    url: `/shows/show-${i + 1}`,
  }))
}

/** A venue alert carrying its list: `listed` entries, `count` shows in all. */
function listedVenueAlert(
  listed: number,
  count = listed,
  overrides: Partial<NotificationLogEntry> = {}
): NotificationLogEntry {
  return venueShowAlert({
    alert_venue_url: '/venues/valley-bar',
    alert_show_timezone: 'America/Phoenix',
    alert_show_count: count,
    alert_shows: alertShows(listed),
    ...overrides,
  })
}

/** The show lines rendered, by their accessible names. */
function showLines(): string[] {
  return screen
    .queryAllByRole('link', { name: /^\w{3} \w{3} \d+ Show \d+$/ })
    .map(link => link.textContent ?? '')
}

function control() {
  return screen.queryByRole('button', { name: /^\[Show / })
}

describe('NotificationList: venue alert show list', () => {
  it('lists five shows and offers the rest when the alert has six', () => {
    render(<NotificationList entries={[listedVenueAlert(6)]} />)
    expect(screen.getByText('added 6 new shows')).toBeInTheDocument()
    expect(showLines()).toHaveLength(5)
    expect(control()).toHaveTextContent('[Show all 6]')
    expect(control()).toHaveAttribute('aria-expanded', 'false')
    // The list replaces the summary rather than repeating it.
    expect(screen.queryByText(/Sat Aug 29 Oneida/)).not.toBeInTheDocument()
  })

  it('lists all five, with no control, when the alert has five', () => {
    render(<NotificationList entries={[listedVenueAlert(5)]} />)
    expect(showLines()).toHaveLength(5)
    expect(control()).not.toBeInTheDocument()
  })

  it('lists one line for a one-show alert', () => {
    render(<NotificationList entries={[listedVenueAlert(1)]} />)
    expect(screen.getByText('added a new show')).toBeInTheDocument()
    expect(showLines()).toEqual(['Wed Jan 27 Show 1'])
    expect(control()).not.toBeInTheDocument()
  })

  it('links each line, date then title on the venue clock, to its show', () => {
    render(<NotificationList entries={[listedVenueAlert(2)]} />)
    const first = screen.getByRole('link', { name: 'Wed Jan 27 Show 1' })
    expect(first).toHaveAttribute('href', '/shows/show-1')
    expect(screen.getByRole('link', { name: 'Thu Jan 28 Show 2' })).toHaveAttribute(
      'href',
      '/shows/show-2'
    )
    expect(screen.getByRole('link', { name: 'Valley Bar' })).toHaveAttribute(
      'href',
      '/venues/valley-bar'
    )
  })

  it('opens and closes the rest in place and says which it is', async () => {
    const user = userEvent.setup()
    render(<NotificationList entries={[listedVenueAlert(11)]} />)
    const button = control()!
    const list = document.getElementById(button.getAttribute('aria-controls')!)
    expect(list).not.toBeNull()
    expect(within(list!).getAllByRole('link')).toHaveLength(5)

    await user.click(button)
    expect(showLines()).toHaveLength(11)
    expect(control()).toHaveTextContent('[Show fewer]')
    expect(control()).toHaveAttribute('aria-expanded', 'true')

    await user.click(control()!)
    expect(showLines()).toHaveLength(5)
    expect(control()).toHaveTextContent('[Show all 11]')
    expect(control()).toHaveAttribute('aria-expanded', 'false')
  })

  it('over the cap: lists the first 100, then one line to the venue for the rest', async () => {
    const user = userEvent.setup()
    render(<NotificationList entries={[listedVenueAlert(100, 101)]} />)
    expect(screen.getByText('added 101 new shows')).toBeInTheDocument()
    expect(control()).toHaveTextContent('[Show first 100]')
    expect(screen.queryByText(/more at Valley Bar/)).not.toBeInTheDocument()

    await user.click(control()!)
    expect(showLines()).toHaveLength(100)
    expect(
      screen.getByRole('link', { name: 'and 1 more at Valley Bar' })
    ).toHaveAttribute('href', '/venues/valley-bar')
  })

  it('at exactly the cap: offers all of them and adds no last line', async () => {
    const user = userEvent.setup()
    render(<NotificationList entries={[listedVenueAlert(100)]} />)
    expect(control()).toHaveTextContent('[Show all 100]')
    await user.click(control()!)
    expect(showLines()).toHaveLength(100)
    expect(screen.queryByText(/more at/)).not.toBeInTheDocument()
  })

  it('marks the row read from the venue link, a show line and the last line, never from the control', async () => {
    const user = userEvent.setup()
    const onItemClick = vi.fn()
    const entry = listedVenueAlert(100, 120)
    render(<NotificationList entries={[entry]} onItemClick={onItemClick} />)

    await user.click(control()!)
    await user.click(control()!)
    expect(onItemClick).not.toHaveBeenCalled()

    await user.click(screen.getByRole('link', { name: 'Valley Bar' }))
    await user.click(screen.getByRole('link', { name: 'Wed Jan 27 Show 1' }))
    await user.click(control()!)
    await user.click(screen.getByRole('link', { name: 'and 20 more at Valley Bar' }))
    expect(onItemClick).toHaveBeenCalledTimes(3)
    expect(onItemClick).toHaveBeenCalledWith(entry)
  })

  it('keeps [mark read] working on a listed row', async () => {
    const user = userEvent.setup()
    const onMarkRead = vi.fn()
    const onItemClick = vi.fn()
    const entry = listedVenueAlert(6)
    render(
      <NotificationList entries={[entry]} onMarkRead={onMarkRead} onItemClick={onItemClick} />
    )
    await user.click(screen.getByRole('button', { name: '[mark read]' }))
    expect(onMarkRead).toHaveBeenCalledWith(entry)
    expect(onItemClick).not.toHaveBeenCalled()
  })

  it('falls back to the summary when the payload carries no list', () => {
    render(
      <NotificationList entries={[venueShowAlert({ alert_shows: undefined })]} />
    )
    expect(
      screen.getByText('Sat Aug 29 Oneida · Fri Sep 5 Chat Pile · Sat Sep 6 Turnstile')
    ).toBeInTheDocument()
    expect(showLines()).toHaveLength(0)
    expect(control()).not.toBeInTheDocument()
  })

  it('opens the arrival row, focuses it and scrolls it into view', () => {
    const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
    scrollIntoView.mockClear()
    render(
      <NotificationList
        entries={[commentReply(), listedVenueAlert(11)]}
        variant="page"
        arrivalEntryId={7}
      />
    )
    expect(showLines()).toHaveLength(11)
    expect(control()).toHaveAttribute('aria-expanded', 'true')
    const row = screen.getByRole('link', { name: 'Valley Bar' }).closest('li')
    expect(document.activeElement).toBe(row)
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
  })

  it('leaves every row as it is when the arrival names another row', () => {
    const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
    scrollIntoView.mockClear()
    render(
      <NotificationList entries={[listedVenueAlert(11)]} variant="page" arrivalEntryId={999} />
    )
    expect(showLines()).toHaveLength(5)
    expect(document.activeElement).toBe(document.body)
    expect(scrollIntoView).not.toHaveBeenCalled()
  })

  it('reveals a row that becomes the arrival row after it mounted, as on a client navigation', () => {
    const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
    scrollIntoView.mockClear()
    const claimArrivalReveal = vi.fn(() => true)
    const entries = [listedVenueAlert(11)]
    const { rerender } = render(
      <NotificationList
        entries={entries}
        variant="page"
        arrivalEntryId={null}
        claimArrivalReveal={claimArrivalReveal}
      />
    )
    expect(control()).toHaveAttribute('aria-expanded', 'false')
    expect(scrollIntoView).not.toHaveBeenCalled()

    rerender(
      <NotificationList
        entries={entries}
        variant="page"
        arrivalEntryId={7}
        claimArrivalReveal={claimArrivalReveal}
      />
    )
    expect(control()).toHaveAttribute('aria-expanded', 'true')
    expect(document.activeElement).toBe(
      screen.getByRole('link', { name: 'Valley Bar' }).closest('li')
    )
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
    expect(claimArrivalReveal).toHaveBeenCalledTimes(1)
    expect(claimArrivalReveal).toHaveBeenCalledWith(7)
  })

  it('keeps a list as the reader left it when its row moves to another list that shares the choices', async () => {
    const user = userEvent.setup()
    // The inbox renders unread and read rows as two lists; marking a row
    // read moves it from one to the other, which mounts a new row.
    function Inbox({ read }: { read: boolean }) {
      const showListChoices = useShowListChoices()
      const entries = [
        listedVenueAlert(11, 11, {
          read_at: read ? new Date().toISOString() : null,
        }),
      ]
      return read ? (
        <NotificationList
          key="read"
          entries={entries}
          variant="page"
          dimmed
          showListChoices={showListChoices}
        />
      ) : (
        <NotificationList
          key="unread"
          entries={entries}
          variant="page"
          showListChoices={showListChoices}
        />
      )
    }
    const { rerender } = render(<Inbox read={false} />)
    await user.click(control()!)
    expect(control()).toHaveAttribute('aria-expanded', 'true')

    rerender(<Inbox read />)
    expect(control()).toHaveAttribute('aria-expanded', 'true')
    expect(showLines()).toHaveLength(11)
  })

  it('without shared choices, each list keeps its own', async () => {
    const user = userEvent.setup()
    const { rerender } = render(
      <NotificationList key="a" entries={[listedVenueAlert(11)]} variant="popover" />
    )
    await user.click(control()!)
    expect(control()).toHaveAttribute('aria-expanded', 'true')

    rerender(
      <NotificationList key="b" entries={[listedVenueAlert(11)]} variant="popover" />
    )
    expect(control()).toHaveAttribute('aria-expanded', 'false')
  })

  it('opens the arrival row without moving the page or focus when the parent has already brought it', () => {
    const scrollIntoView = vi.mocked(Element.prototype.scrollIntoView)
    scrollIntoView.mockClear()
    render(
      <NotificationList
        entries={[listedVenueAlert(11)]}
        variant="page"
        arrivalEntryId={7}
        claimArrivalReveal={() => false}
      />
    )
    expect(control()).toHaveAttribute('aria-expanded', 'true')
    expect(document.activeElement).toBe(document.body)
    expect(scrollIntoView).not.toHaveBeenCalled()
  })

  it('reaches every link and the control by keyboard, in reading order', async () => {
    const user = userEvent.setup()
    render(
      <NotificationList
        entries={[listedVenueAlert(100, 101)]}
        variant="page"
        onMarkRead={vi.fn()}
        arrivalEntryId={7}
        claimArrivalReveal={() => false}
      />
    )
    const order: string[] = []
    for (let i = 0; i < 104; i++) {
      await user.tab()
      order.push(document.activeElement?.textContent ?? '')
    }
    expect(order[0]).toBe('Valley Bar')
    expect(order.slice(1, 101)).toEqual(showLines())
    expect(order[101]).toBe('and 1 more at Valley Bar')
    expect(order[102]).toBe('[Show fewer]')
    expect(order[103]).toBe('[mark read]')
  })
})

describe('partitionNotificationsByRead', () => {
  it('splits entries into unread and read groups, preserving order', () => {
    const a = commentReply({ id: 1 })
    const b = commentReply({ id: 2, read_at: new Date().toISOString() })
    const c = commentMention({ id: 3 })
    const { unread, read } = partitionNotificationsByRead([a, b, c])
    expect(unread.map(e => e.id)).toEqual([1, 3])
    expect(read.map(e => e.id)).toEqual([2])
  })
})

describe('EarlierDivider', () => {
  it('renders the EARLIER hairline label', () => {
    render(<EarlierDivider />)
    expect(screen.getByText('Earlier')).toBeInTheDocument()
  })
})
