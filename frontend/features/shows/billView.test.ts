import { describe, expect, it } from 'vitest'
import {
  billNameTexts,
  billView,
  isPartyNight,
  sentenceBill,
  showHeadline,
  showLeadName,
  showTitleText,
} from './billView'
import type { ArtistResponse } from './types'

const one = { name: 'Sample Band One', set_type: 'headliner' }
const two = { name: 'Sample Band Two', set_type: 'opener' }
const comedian = { name: 'Sample Comedian', kind: 'comedy', position: 2 }
const dj = { name: 'DJ Bemo Rouge', kind: null, position: 0 }

/** The bill as one flat list: lead names, then `w/`, then the rest. */
function read(show: Parameters<typeof billView<typeof one>>[0]) {
  const { headliners, plainLead, support } = billView(show)
  return {
    lead: plainLead ?? headliners.map(artist => artist.name),
    support: support.map(act => act.plain ?? act.artist.name),
  }
}

describe('billView', () => {
  it('leaves the title and the kind of night off a bill with artists only', () => {
    expect(
      read({
        title: 'A Titled Concert',
        night_kind: 'dance party',
        artists: [one, two],
        text_acts: [],
      })
    ).toEqual({ lead: ['Sample Band One'], support: ['Sample Band Two'] })
  })

  it('reads a payload without the text-only fields as artists only', () => {
    expect(read({ artists: [one, two] })).toEqual({
      lead: ['Sample Band One'],
      support: ['Sample Band Two'],
    })
  })

  it('leads with the title and its kind when nobody is named', () => {
    expect(
      read({ title: 'Gimme Gimme Disco', night_kind: 'dance party', artists: [] })
    ).toEqual({
      lead: { name: 'Gimme Gimme Disco', kind: 'dance party' },
      support: [],
    })
  })

  it('puts text-only names under the title', () => {
    expect(read({ title: 'Emo Night', artists: [], text_acts: [dj] })).toEqual({
      lead: { name: 'Emo Night', kind: null },
      support: [{ name: 'DJ Bemo Rouge', kind: null }],
    })
  })

  it('keeps an artist in the lead even under a text-only opener', () => {
    expect(
      read({ title: 'Emo Night', artists: [one, two], text_acts: [dj, comedian] })
    ).toEqual({
      lead: ['Sample Band One'],
      support: [
        { name: 'DJ Bemo Rouge', kind: null },
        { name: 'Sample Comedian', kind: 'comedy' },
        'Sample Band Two',
      ],
    })
  })

  it('leads with the first text-only name when there is no title', () => {
    expect(
      read({
        title: '  ',
        night_kind: 'dance party',
        artists: [],
        text_acts: [{ ...comedian, position: 1 }, dj],
      })
    ).toEqual({
      lead: { name: 'DJ Bemo Rouge', kind: null },
      support: [{ name: 'Sample Comedian', kind: 'comedy' }],
    })
  })

  it('names nothing when the show has neither title nor names', () => {
    expect(
      read({ title: ' ', artists: null, text_acts: [{ ...dj, name: ' ' }] })
    ).toEqual({ lead: [], support: [] })
  })

  it('does not repeat a performer the night is titled by, and keeps the kind', () => {
    expect(
      read({
        title: 'Sample Comedian',
        artists: [],
        text_acts: [dj, { ...comedian, name: 'sample comedian' }],
      })
    ).toEqual({
      lead: { name: 'Sample Comedian', kind: 'comedy' },
      support: [{ name: 'DJ Bemo Rouge', kind: null }],
    })
  })

  it('keeps such a performer below when their kind differs from the night', () => {
    expect(
      read({
        title: 'Sample Comedian',
        night_kind: 'album taping',
        artists: [],
        text_acts: [comedian],
      })
    ).toEqual({
      lead: { name: 'Sample Comedian', kind: 'album taping' },
      support: [{ name: 'Sample Comedian', kind: 'comedy' }],
    })
  })

  it('treats a blank kind as unstated', () => {
    expect(read({ title: 'Emo Night', night_kind: ' ', artists: [] }).lead).toEqual({
      name: 'Emo Night',
      kind: null,
    })
  })
})

describe('the names other surfaces print', () => {
  const mixed = { title: '', artists: [one, two], text_acts: [comedian] }

  it('lists everyone in bill order, kinds included', () => {
    expect(billNameTexts(mixed)).toEqual([
      'Sample Band One',
      'Sample Band Two',
      'Sample Comedian (comedy)',
    ])
  })

  it('puts an artist first even under a text-only opener', () => {
    expect(
      billNameTexts({ artists: [one, two], text_acts: [dj, comedian] })
    ).toEqual([
      'Sample Band One',
      'DJ Bemo Rouge',
      'Sample Comedian (comedy)',
      'Sample Band Two',
    ])
  })

  it('titles an untitled mixed bill by its artists alone', () => {
    expect(showTitleText(mixed)).toBe('Sample Band One, Sample Band Two')
  })

  it('titles an untitled bill without artists by its text-only names', () => {
    expect(showTitleText({ artists: [], text_acts: [comedian, dj] })).toBe(
      'DJ Bemo Rouge, Sample Comedian'
    )
    expect(showTitleText({ title: 'Emo Night', text_acts: [dj] })).toBe('Emo Night')
  })

  it('gives a page title the headliner, else the show title', () => {
    const artists = [
      { name: 'Opener', is_headliner: false },
      { name: 'Headliner', is_headliner: true },
    ]
    expect(showLeadName({ title: 'A Titled Concert', artists })).toBe('Headliner')
    expect(showLeadName({ title: 'Emo Night', artists: [], text_acts: [dj] })).toBe(
      'Emo Night'
    )
    expect(showLeadName({ title: '', artists: [] })).toBe('Live Music')
  })

  it.each([
    ['Emo Night at The Rebel Lounge', 'The Rebel Lounge', 'Emo Night'],
    ['Emo Night @ Rebel Lounge', 'The Rebel Lounge', 'Emo Night'],
    ['Emo Night at the Valley Bar', 'Valley Bar', 'Emo Night'],
    ['Gece at İstanbul Hall', 'İstanbul Hall', 'Gece'],
    ['Valley Bar Anniversary', 'Valley Bar', 'Valley Bar Anniversary'],
    ['Valley Bar', 'Valley Bar', 'Valley Bar'],
  ])('leads generated text with %s at %s as %s', (title, venue, lead) => {
    const show = { title, artists: [], venues: [{ name: venue }] }
    expect(showLeadName(show)).toBe(lead)
    expect(sentenceBill(show)[0].name).toBe(lead)
    expect(showHeadline(show)).toBe(title)
  })

  it('headlines an untitled show as lead at venue', () => {
    const venues = [{ name: 'Sample Hall' }]
    expect(showHeadline({ title: '', artists: [one], venues })).toBe(
      'Sample Band One at Sample Hall'
    )
    expect(showHeadline({ title: 'Emo Night', artists: [one], venues })).toBe(
      'Emo Night'
    )
  })

  it('gives sentences the artists in bill order, or the title and its names', () => {
    const artists = [
      { id: 2, name: 'Second', position: 1 },
      { id: 1, name: 'First', position: 0 },
    ] as ArtistResponse[]
    expect(
      sentenceBill({ title: 'Emo Night', artists, text_acts: [comedian] }).map(
        act => act.name
      )
    ).toEqual(['First', 'Second'])
    expect(
      sentenceBill({ title: 'Emo Night', artists: [], text_acts: [dj] })
    ).toEqual([
      { name: 'Emo Night', is_headliner: true },
      { name: 'DJ Bemo Rouge' },
    ])
    expect(sentenceBill({ title: '', artists: [] })).toEqual([])
  })
})

describe('isPartyNight', () => {
  it('needs the mark and a bill without an artist', () => {
    expect(isPartyNight({ is_party_night: true, artists: [] })).toBe(true)
    expect(isPartyNight({ is_party_night: true, artists: null })).toBe(true)
    expect(isPartyNight({ is_party_night: true, artists: [one] })).toBe(false)
    expect(isPartyNight({ is_party_night: false, artists: [] })).toBe(false)
    expect(isPartyNight({ artists: [] })).toBe(false)
  })
})
