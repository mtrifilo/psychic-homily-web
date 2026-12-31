import { showDisplayTitle } from '@/lib/utils/showDisplayTitle'
import { byBillPosition, splitBill } from './utils'
import type { ArtistResponse, ShowTextAct } from './types'

/**
 * The fields that decide how a show is named. Every one is optional or
 * nullable: list payloads and older API builds omit them.
 */
export interface NamedShow<T> {
  title?: string | null
  /** What the source calls the night, for example "dance party". */
  night_kind?: string | null
  artists?: readonly T[] | null
  text_acts?: readonly ShowTextAct[] | null
}

/** A name that has no page of its own, with the source's word for it. */
export interface PlainName {
  name: string
  kind: string | null
}

/** One act on the bill: an artist, or a name to print without a link. */
export type BillAct<T> =
  | { artist: T; plain?: undefined }
  | { artist?: undefined; plain: PlainName }

export interface BillView<T> {
  /** The artists who lead. Empty exactly when no artist is on the bill. */
  headliners: T[]
  /**
   * What leads when no artist is on the bill: the show's title, or its first
   * text-only name when it has no title. Null when an artist leads, and when
   * nothing names the show.
   */
  plainLead: PlainName | null
  /** Everyone under the lead, in bill order. */
  support: BillAct<T>[]
}

function plainName(
  name: string | null | undefined,
  kind: string | null | undefined
): PlainName | null {
  const trimmed = name?.trim()
  return trimmed ? { name: trimmed, kind: kind?.trim() || null } : null
}

/**
 * The running order: `artists` with each text act inserted. A text act's
 * `position` is its place on the whole bill, so inserting them lowest first
 * restores it. `toEntry` answers null for an act to leave out.
 */
export function withTextActs<E>(
  artists: readonly E[],
  textActs: readonly ShowTextAct[] | null | undefined,
  toEntry: (act: ShowTextAct) => E | null
): E[] {
  const bill = [...artists]
  for (const act of [...(textActs ?? [])].sort((a, b) => a.position - b.position)) {
    const entry = toEntry(act)
    if (entry) bill.splice(act.position, 0, entry)
  }
  return bill
}

/** Artists and text-only names as one bill. */
function wholeBill<T>(show: NamedShow<T>): BillAct<T>[] {
  return withTextActs<BillAct<T>>(
    (show.artists ?? []).map(artist => ({ artist })),
    show.text_acts,
    act => {
      const plain = plainName(act.name, act.kind)
      return plain && { plain }
    }
  )
}

/**
 * Whether the show is a party night: marked as one, with no artist on the bill.
 * The mark alone does not make one, and neither does a stated kind of night.
 */
export function isPartyNight(show: {
  is_party_night?: boolean | null
  artists?: readonly unknown[] | null
}): boolean {
  return Boolean(show.is_party_night) && !show.artists?.length
}

/** The title, or the first name on a bill that names no artist. */
function plainLeadOf(show: NamedShow<unknown>): PlainName | null {
  return (
    plainName(show.title, show.night_kind) ??
    wholeBill({ text_acts: show.text_acts })[0]?.plain ??
    null
  )
}

/**
 * Everyone on the bill as one run, for a surface that prints no `w/`. In bill
 * order, except that an artist leads even under a text-only opener.
 */
export function flatBill<T>(show: NamedShow<T>): BillAct<T>[] {
  const bill = wholeBill(show)
  const lead = bill.find(act => act.artist)
  return lead ? [lead, ...bill.filter(act => act !== lead)] : bill
}

/**
 * Who leads a show and who follows, for every surface that prints a bill.
 *
 * An artist on the bill always leads, by `splitBill`'s rule, and then neither
 * the title nor the kind of night is part of the bill. With no artist, the
 * title leads. The caller passes `artists` in bill order.
 */
export function billView<
  T extends { name: string; set_type?: string | null; is_headliner?: boolean | null },
>(show: NamedShow<T>): BillView<T> {
  const bill = wholeBill(show)
  const { headliners } = splitBill([...(show.artists ?? [])])

  if (headliners.length > 0) {
    const leads = new Set(headliners)
    return {
      headliners,
      plainLead: null,
      support: bill.filter(act => !act.artist || !leads.has(act.artist)),
    }
  }

  const lead = plainLeadOf(show)
  if (!lead) return { headliners, plainLead: null, support: [] }
  // A solo night is often titled by its only performer: that name is the lead,
  // not also the support, and its kind stands in for an unstated night kind.
  // It stays in the support only to state a kind that differs from the night's.
  const titled = bill.find(
    act => act.plain?.name.toLowerCase() === lead.name.toLowerCase()
  )
  const kind = lead.kind ?? titled?.plain?.kind ?? null
  const repeats = titled?.plain && (titled.plain.kind ?? kind) === kind
  return {
    headliners,
    plainLead: { name: lead.name, kind },
    support: repeats ? bill.filter(act => act !== titled) : bill,
  }
}

/** `Sample Comedian (comedy)`, for a surface that prints names as one string. */
export function plainNameText({ name, kind }: PlainName): string {
  return kind ? `${name} (${kind})` : name
}

/** The names on the bill that have no artist page, in bill order. */
export function plainNamesOf(show: NamedShow<unknown>): PlainName[] {
  return wholeBill(show).flatMap(act => (act.plain ? [act.plain] : []))
}

/** `flatBill` as strings. */
export function billNameTexts(show: NamedShow<{ name: string }>): string[] {
  return flatBill(show).map(act =>
    act.plain ? plainNameText(act.plain) : act.artist.name
  )
}

/**
 * `showDisplayTitle` for a whole show. The names standing in for a missing
 * title are the artists, or the text-only names when no artist is on the bill:
 * on a mixed bill those are left out on purpose, as calendar entries, alerts
 * and emails leave them out. The kind of night is not part of it.
 */
export function showTitleText(show: NamedShow<{ name: string }>): string {
  const artists = show.artists ?? []
  const names = artists.length > 0 ? artists : plainNamesOf(show)
  return showDisplayTitle(
    show.title,
    names.map(({ name }) => name)
  )
}

type ShowVenues = { venues?: ReadonlyArray<{ name: string }> | null }

/**
 * `Emo Night at Sample Hall` as `Emo Night`, when Sample Hall is the venue. For
 * a title used as a lead in generated text, which adds the venue itself.
 */
function withoutVenue(name: string, venueName: string | undefined): string {
  const venue = venueName?.trim().replace(/^the /i, '')
  if (!venue) return name
  for (const suffix of [` at the ${venue}`, ` at ${venue}`, ` @ the ${venue}`, ` @ ${venue}`]) {
    const ending = name.slice(-suffix.length)
    if (ending.toLowerCase() === suffix.toLowerCase()) {
      return name.slice(0, -suffix.length).trim() || name
    }
  }
  return name
}

/**
 * The names a generated sentence about the show states, for
 * `showEventDescription`: the artists in bill order, or with no artist on the
 * bill its lead and everyone under it.
 */
export function sentenceBill(
  show: NamedShow<ArtistResponse> & ShowVenues
): Array<{ name: string; set_type?: string; is_headliner?: boolean | null }> {
  if (show.artists && show.artists.length > 0) {
    return [...show.artists].sort(byBillPosition)
  }
  const { plainLead, support } = billView(show)
  if (!plainLead) return []
  return [
    {
      name: withoutVenue(plainLead.name, show.venues?.[0]?.name),
      is_headliner: true,
    },
    ...support.flatMap(act => (act.plain ? [{ name: act.plain.name }] : [])),
  ]
}

type LeadNameShow = NamedShow<{ name: string; is_headliner?: boolean | null }> &
  ShowVenues

/**
 * The one name a page title or a share card gives a show: its headliner, or
 * with no artist on the bill its title. Callers print the venue after it.
 */
export function showLeadName(show: LeadNameShow): string {
  const artists = show.artists ?? []
  return (
    artists.find(artist => artist.is_headliner)?.name ||
    artists[0]?.name ||
    withoutVenue(plainLeadOf(show)?.name ?? '', show.venues?.[0]?.name) ||
    'Live Music'
  )
}

/**
 * The show's title, or `{lead} at {venue}` for a show without one: the form
 * share cards and structured data use, where `showTitleText` lists every name.
 */
export function showHeadline(show: LeadNameShow): string {
  return (
    show.title?.trim() ||
    `${showLeadName(show)} at ${show.venues?.[0]?.name || 'TBA'}`
  )
}
