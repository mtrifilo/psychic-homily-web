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
 * Artists and text-only names as one bill. A text act's `position` is its place
 * on the whole bill, so inserting them lowest first restores the running order.
 */
export function wholeBill<T>(show: NamedShow<T>): BillAct<T>[] {
  const bill: BillAct<T>[] = (show.artists ?? []).map(artist => ({ artist }))
  const textActs = [...(show.text_acts ?? [])].sort(
    (a, b) => a.position - b.position
  )
  for (const act of textActs) {
    const plain = plainName(act.name, act.kind)
    if (plain) bill.splice(act.position, 0, { plain })
  }
  return bill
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

  const title = plainName(show.title, show.night_kind)
  if (title) return { headliners, plainLead: title, support: bill }
  return {
    headliners,
    plainLead: bill[0]?.plain ?? null,
    support: bill.slice(1),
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

/** Everyone on the bill as strings, in bill order. */
export function billNameTexts(show: NamedShow<{ name: string }>): string[] {
  return wholeBill(show).map(act =>
    act.plain ? plainNameText(act.plain) : act.artist.name
  )
}

/**
 * The names that stand in for a missing title: the artists, or the text-only
 * names when no artist is on the bill. On a mixed bill the text-only names are
 * left out on purpose, as calendar entries, alerts and emails leave them out.
 */
export function titleFallbackNames(show: NamedShow<{ name: string }>): string[] {
  const artists = show.artists ?? []
  if (artists.length > 0) return artists.map(artist => artist.name)
  return (show.text_acts ?? []).map(act => act.name)
}

/**
 * The names a generated sentence about the show states, for
 * `showEventDescription`: the artists in bill order, or with no artist on the
 * bill its lead and everyone under it.
 */
export function sentenceBill(
  show: NamedShow<ArtistResponse>
): Array<{ name: string; set_type?: string; is_headliner?: boolean | null }> {
  if (show.artists && show.artists.length > 0) {
    return [...show.artists].sort(byBillPosition)
  }
  const { plainLead, support } = billView(show)
  if (!plainLead) return []
  return [
    { name: plainLead.name, is_headliner: true },
    ...support.flatMap(act => (act.plain ? [{ name: act.plain.name }] : [])),
  ]
}

type LeadNameShow = NamedShow<{ name: string; is_headliner?: boolean | null }>

/**
 * The one name a page title or a share card gives a show: its headliner, or
 * with no artist on the bill its title.
 */
export function showLeadName(show: LeadNameShow): string {
  const artists = show.artists ?? []
  return (
    artists.find(artist => artist.is_headliner)?.name ||
    artists[0]?.name ||
    billView({ ...show, artists: [] }).plainLead?.name ||
    'Live Music'
  )
}

/** The show's title, or `{lead} at {venue}` for a show without one. */
export function showHeadline(
  show: LeadNameShow & { venues?: ReadonlyArray<{ name: string }> | null }
): string {
  return (
    show.title?.trim() ||
    `${showLeadName(show)} at ${show.venues?.[0]?.name || 'TBA'}`
  )
}
