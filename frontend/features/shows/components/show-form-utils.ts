import {
  parseISOToDateAndTime,
  resolveLocalClockToUTC,
} from '@/lib/utils/timeUtils'
import { resolveShowTimezone } from '@/lib/utils/formatters'
import { showTimingInput } from '../utils'
import { isPartyNight, withTextActs } from '../billView'
import type { SubmitTextAct } from '../hooks/useShowSubmit'
import type { SetType, ShowResponse, VenueResponse } from '../types'
import type { ExtractedShowData } from '@/lib/types/extraction'

/**
 * Human labels for every bill role, for the show FORM.
 *
 * Typed as an EXHAUSTIVE Record on purpose. `SetType` is derived from the
 * generated OpenAPI enum, so a value added on the backend widens the union and
 * this object stops compiling until somebody supplies a label. That compile
 * error is the guard: without it a stale client would silently coerce the new
 * role to the neutral default and overwrite it on the next save.
 *
 * These strings are form copy only. How a role is ANNOTATED on a show page is
 * a separate decision and deliberately not defined here.
 */
const SET_TYPE_LABELS: Record<SetType, string> = {
  headliner: 'Headliner',
  direct_support: 'Direct support',
  opener: 'Opener',
  special_guest: 'Special guest',
  dj: 'DJ',
  performer: 'Performer (slot unknown)',
}

/**
 * The vocabulary in presentation order: top of bill first, then descending
 * specificity, with the neutral default last. Mirrors the order of
 * contracts.SetTypeVocabulary() in
 * backend/internal/services/contracts/set_type.go.
 *
 * Order cannot be derived from a union (TypeScript unions are unordered), so
 * this list is written out. `satisfies` pins every entry to a real SetType, and
 * the exhaustiveness assertion below pins the reverse direction.
 */
export const SET_TYPE_VALUES = [
  'headliner',
  'direct_support',
  'opener',
  'special_guest',
  'dj',
  'performer',
] as const satisfies readonly SetType[]

/**
 * Compile-time proof that SET_TYPE_VALUES covers the whole vocabulary. If the
 * backend adds a role and the ordered list above is not updated, this type
 * resolves to `never` and the assignment below fails to build.
 */
type UnlistedSetType = Exclude<SetType, (typeof SET_TYPE_VALUES)[number]>
const _everySetTypeIsListed: UnlistedSetType extends never ? true : never = true
void _everySetTypeIsListed

/** The set_type choices offered in the show form, in presentation order. */
export const SET_TYPE_OPTIONS: ReadonlyArray<{
  value: SetType
  label: string
}> = SET_TYPE_VALUES.map(value => ({ value, label: SET_TYPE_LABELS[value] }))

/** The value written when nobody has curated an act's slot. */
export const DEFAULT_SET_TYPE: SetType = 'performer'

/**
 * Coerce a server-supplied set_type into the vocabulary the form can render.
 *
 * Falls back to the neutral default rather than dropping the row or guessing a
 * role. This is a DISPLAY coercion, and it is only safe because it should be
 * unreachable: every backend write path validates against the same vocabulary,
 * the PSY-1673 migration normalized the rows that predate it, and SetType is
 * derived from the generated enum so this build cannot fall behind the server
 * without failing to compile. If it ever does fire, the form will send the
 * coerced value back on save.
 */
export function toSetType(value: string | null | undefined): SetType {
  return SET_TYPE_VALUES.find(known => known === value) ?? DEFAULT_SET_TYPE
}

/**
 * Resolve the bill role for an inbound record that may carry either signal.
 *
 * The same precedence the backend applies when writing the row: a curated
 * set_type wins, the legacy is_headliner flag decides only in its absence, and
 * anything else is the neutral default. Named rather than inlined so the one
 * caller that needs it today (the AI-extraction merge) and any future importer
 * share a ladder instead of each carrying a private copy.
 *
 * Note it never infers a headliner from list position: that inference belongs
 * to the write path, which knows the whole bill.
 */
export function resolveFormSetType(source: {
  set_type?: string | null
  is_headliner?: boolean | null
}): SetType {
  if (source.set_type) return toSetType(source.set_type)
  return source.is_headliner ? 'headliner' : DEFAULT_SET_TYPE
}

export interface FormArtist {
  /**
   * Stable per-entry identifier used as the React key in the artists list.
   * Transient (UI-only) — never sent to the backend. Required so add/remove/reorder
   * does not let React reuse the wrong DOM/component state across siblings.
   */
  _clientId: string
  name: string
  /**
   * The act's curated bill role, and the form's SINGLE source of truth for
   * headliner-ness: is_headliner is derived from it at submit time, never
   * tracked alongside it, so the two cannot drift apart in form state.
   */
  set_type: SetType
  matched_id?: number
  /** The match is a typed name that equals an artist's, not a pick. */
  matched_by_name?: boolean
  instagram_handle?: string
  /**
   * The name is stored as text, with no artist page. It means nothing beside a
   * `matched_id`; read it through {@link isNameOnly}.
   */
  name_only?: boolean
  /** What the source calls a name-only act. */
  kind?: string
  /**
   * Where a stored name-only act was when the form opened: `row` is its place
   * on the resolved bill, which is its index among the named rows, and `stated`
   * the place somebody gave it, null when nobody did.
   */
  stored_place?: { row: number; stated: number | null }
}

/** A row nobody has typed a name in. */
export function isBlankRow(row: Pick<FormArtist, 'name'>): boolean {
  return row.name.trim() === ''
}

/** Whether the row is a name to store as text, not an artist. */
export function isNameOnly(
  row: Pick<FormArtist, 'name_only' | 'matched_id'>
): boolean {
  return Boolean(row.name_only) && !row.matched_id
}

type BillRow = Pick<FormArtist, 'name' | 'name_only' | 'matched_id'>

/** Whether the row is an act that has, or will get, an artist page. */
function isArtistRow(row: BillRow): boolean {
  return !isBlankRow(row) && !isNameOnly(row)
}

/** Whether anyone on the bill has, or will get, an artist page. */
export function billHasArtist(rows: readonly BillRow[]): boolean {
  return rows.some(isArtistRow)
}

/**
 * A name as the API compares name-only acts (NormalizeShowTextActs in the
 * backend): trimmed, and each character lowered to one character. Lowering the
 * whole string picks a final sigma by its place in the word, and lowers "İ" to
 * two characters; Go does neither.
 */
function nameOnlyKey(name: string): string {
  return Array.from(name.trim(), char => Array.from(char.toLowerCase())[0]).join('')
}

/** The indexes of the name-only rows whose name an earlier one already has. */
export function repeatedNameOnlyRows(rows: readonly BillRow[]): number[] {
  const seen = new Set<string>()
  return rows.flatMap((row, index) => {
    if (isBlankRow(row) || !isNameOnly(row)) return []
    const key = nameOnlyKey(row.name)
    if (seen.has(key)) return [index]
    seen.add(key)
    return []
  })
}

/** Artist entry as sent to the show create/update endpoints. */
export interface ArtistPayload {
  id?: number
  name: string
  is_headliner: boolean
  set_type: SetType
  instagram_handle?: string
}

/**
 * Map the form's artist rows onto the API payload, without the blank and the
 * name-only ones.
 *
 * is_headliner is derived here rather than carried: the backend treats
 * set_type as authoritative and derives the flag the same way, and sending
 * both keeps older readers of the response working.
 */
export function toArtistPayloads(artists: FormArtist[]): ArtistPayload[] {
  return artists.filter(isArtistRow).map(artist => ({
    id: artist.matched_id,
    name: artist.name,
    is_headliner: artist.set_type === 'headliner',
    set_type: artist.set_type,
    instagram_handle: artist.matched_id
      ? undefined
      : artist.instagram_handle || undefined,
  }))
}

/**
 * The name-only rows as the API's `text_acts`.
 *
 * A new name states its place only when an artist follows it, which is when its
 * row says something: behind the last artist, "after everyone else" is the same
 * place and stays right when the bill grows. That place counts only the acts
 * the API will put above it (PlaceShowTextActs in the backend), so not one that
 * goes last wherever its row is: an unplaced act, or one whose stated place is
 * past the end of the bill so far. A stored
 * act keeps the place it was given, or stays unplaced, unless a change to the
 * rows above moved it.
 */
export function toTextActPayloads(rows: FormArtist[]): SubmitTextAct[] {
  const billed = rows.filter(row => !isBlankRow(row))
  let actsAbove = 0
  return billed.flatMap((row, index) => {
    if (!isNameOnly(row)) {
      actsAbove += 1
      return []
    }
    const stored = row.stored_place
    const keepsPlace = stored && (stored.stated === null || stored.row === index)
    const rowPlace = billHasArtist(billed.slice(index + 1)) ? actsAbove : undefined
    const position = keepsPlace ? (stored.stated ?? undefined) : rowPlace
    const billReachesPlace = position !== undefined && position <= actsAbove
    if (billReachesPlace) actsAbove += 1
    return [
      {
        name: row.name.trim(),
        kind: row.kind?.trim() || undefined,
        position,
      },
    ]
  })
}

interface NightPayload {
  text_acts?: SubmitTextAct[]
  night_kind?: string
  is_party_night?: boolean
}

/**
 * What the form says beyond the artists. The party mark counts only while no
 * artist is on the bill, whatever the form still remembers of the box.
 */
function nightValues(value: FormValues) {
  const hasArtist = billHasArtist(value.artists)
  return {
    hasArtist,
    textActs: toTextActPayloads(value.artists),
    nightKind: value.night_kind.trim(),
    party: value.is_party_night && !hasArtist,
  }
}

/**
 * {@link nightValues} for a create. A key with nothing to say is left out, so a
 * show with only artists sends none of them.
 */
export function nightCreateFields(value: FormValues): NightPayload {
  const { textActs, nightKind, party } = nightValues(value)
  return {
    text_acts: textActs.length > 0 ? textActs : undefined,
    night_kind: nightKind || undefined,
    is_party_night: party || undefined,
  }
}

/**
 * {@link nightValues} for an edit, where an omitted key leaves the stored value.
 * The text acts are sent when they changed, and when the show's last artist was
 * removed, since the API removes that one only beside them. Everything is
 * compared with what these values were read from, so a change somebody else
 * makes while the form is open is not undone by an edit that left the field
 * alone. A mark on a show that now has an artist is taken off, so removing the
 * artist later does not bring the party night back.
 */
export function nightUpdateFields(value: FormValues): NightPayload {
  const stored = value.stored_night
  const { hasArtist, textActs, nightKind, party } = nightValues(value)
  return {
    text_acts:
      JSON.stringify(textActs) !== JSON.stringify(stored?.text_acts ?? []) ||
      (!hasArtist && stored?.has_artists)
        ? textActs
        : undefined,
    night_kind:
      nightKind !== (stored?.night_kind ?? '') ? nightKind : undefined,
    is_party_night:
      party !== Boolean(stored?.is_party_night) ? party : undefined,
  }
}

/**
 * Build a FormArtist, minting a fresh _clientId. Always use this when creating
 * a new entry (initial form values, add-artist button, AI extraction) so the
 * artists list always has stable keys.
 */
export function makeFormArtist(
  artist: Omit<FormArtist, '_clientId'>
): FormArtist {
  return { ...artist, _clientId: crypto.randomUUID() }
}

export interface FormValues {
  title: string
  artists: FormArtist[]
  /** What the source calls the night. It does not make the show a party night. */
  night_kind: string
  /** The party box. It holds its tick while an artist on the bill hides it. */
  is_party_night: boolean
  /**
   * On an edit, what the show stored when these values were read from it. It
   * lives here because the form takes new values from a refetched show until
   * somebody edits a field, and the two have to stay from the same read.
   */
  stored_night?: {
    has_artists: boolean
    /** As {@link toTextActPayloads} would send them back unchanged. */
    text_acts: SubmitTextAct[]
    night_kind: string
    is_party_night: boolean
  }
  venue: {
    id?: number
    name: string
    city: string
    state: string
    address: string
  }
  date: string
  time: string
  /**
   * `cost` is the show's price, and the ADVANCE price when `door_cost` is
   * filled too. Both are free text run through {@link parseCost}; a blank
   * field makes no claim about the other.
   */
  cost: string
  door_cost: string
  ages: string
  description: string
  image_url: string
}

/**
 * The wall clock a show is saved on when the time field is left blank.
 *
 * The same 20:00 venue-local convention the ingest writers use for a listing
 * that states a day and no time, so a show entered here and the same show
 * ingested elsewhere land on one instant.
 */
export const DEFAULT_EVENT_TIME = '20:00'

/**
 * What a `<input type="date">` puts in the date field once it holds a day: a
 * four-digit year, a month and a day. The field is otherwise the empty string,
 * and resolving a clock on that throws.
 */
const DATE_ONLY_PATTERN = /^\d{4}-\d{2}-\d{2}$/

/** What a `<input type="time">` puts in the time field once it holds a clock. */
const TIME_ONLY_PATTERN = /^\d{2}:\d{2}$/

/**
 * Whether a string names a day that exists.
 *
 * The shape is not enough: `Date.UTC` rolls an out-of-range day forward, so
 * `2026-02-31` resolves silently to March 3 and stores a show on a date nobody
 * chose. Reading the parts back off the composed instant is what rejects it.
 */
function isCalendarDay(dateString: string): boolean {
  if (!DATE_ONLY_PATTERN.test(dateString)) return false
  const [year, month, day] = dateString.split('-').map(Number)
  const probe = new Date(Date.UTC(year, month - 1, day))
  return (
    probe.getUTCFullYear() === year &&
    probe.getUTCMonth() === month - 1 &&
    probe.getUTCDate() === day
  )
}

/**
 * The instant the form's date and time fields name, and whether the venue's
 * zone has that wall clock at all. Null when the date field does not name a day
 * that exists, which covers the blank a fresh create form opens with and a day
 * outside its own month.
 *
 * ONE function, and one resolution inside it, because the form asks this twice
 * and the two answers have to be about the same clock: the schema asks whether
 * to refuse the save, and the submit asks what to send. A blank time field means
 * the 20:00 convention in both, so the clock this judges is the clock it would
 * store. Both read the venue's own IANA zone before the US state map, which
 * answers America/Phoenix for every non-US venue (PSY-1873). That order is what
 * the schema and the submit must agree on: America/Phoenix never transitions, so
 * judging a clock on it while storing on the venue's real zone would pass every
 * gap clock at a non-US venue.
 *
 * `clockExists` is false only inside the window a spring-forward skips, where
 * the wall clock never happened. `eventDate` still carries an instant there;
 * the caller decides whether an instant for a clock that never happened is fit
 * to store.
 */
export function resolveFormEventDate(
  value: {
    date: string
    time: string
    venue: { state: string }
  },
  venueTimezone: string | null | undefined
): { eventDate: string; clockExists: boolean } | null {
  if (!isCalendarDay(value.date)) return null
  // A time this cannot read is a time the `<input type="time">` renders blank,
  // so the user sees an empty field and the 20:00 convention is what they would
  // submit. The AI extraction route puts the model's string in this field
  // without checking its shape.
  const time = TIME_ONLY_PATTERN.test(value.time) ? value.time : DEFAULT_EVENT_TIME
  const timezone = resolveShowTimezone(value.venue.state, venueTimezone)
  const { utc, exists } = resolveLocalClockToUTC(value.date, time, timezone)
  return { eventDate: utc, clockExists: exists }
}

/** The one row of a bill nobody is on yet. */
function openingRow(): FormArtist {
  return makeFormArtist({
    name: '',
    set_type: 'headliner',
    matched_id: undefined,
    instagram_handle: undefined,
  })
}

export const defaultFormValues: FormValues = {
  title: '',
  artists: [openingRow()],
  night_kind: '',
  is_party_night: false,
  venue: { id: undefined, name: '', city: '', state: '', address: '' },
  date: '',
  time: DEFAULT_EVENT_TIME,
  cost: '',
  door_cost: '',
  ages: '',
  description: '',
  image_url: '',
}

/**
 * A stored bill as form rows, in running order. The form always has a row to
 * type in, so an empty bill opens on a blank one.
 */
function billToRows(show: ShowResponse): FormArtist[] {
  const artists = show.artists.map(artist =>
    makeFormArtist({
      name: artist.name,
      set_type: toSetType(artist.set_type),
      matched_id: artist.id,
      instagram_handle: undefined,
    })
  )
  const rows = withTextActs(artists, show.text_acts, act =>
    makeFormArtist({
      name: act.name,
      set_type: DEFAULT_SET_TYPE,
      name_only: true,
      kind: act.kind ?? '',
      stored_place: {
        row: act.position,
        // A response from an API build without the key does not say who placed
        // the act, so it keeps the place it is shown at.
        stated: act.stated_position === undefined ? act.position : act.stated_position,
      },
    })
  )
  return rows.length > 0 ? rows : [openingRow()]
}

/**
 * Convert ShowResponse data to form values for editing
 */
export function showToFormValues(show: ShowResponse): FormValues {
  const venue = show.venues[0]
  // Same resolver AND the same inputs the show PAGE renders with (PSY-1873).
  // Reading the stored instant back through a different zone than it is
  // displayed in would show the editor a date and time nobody else sees, and
  // saving would then rewrite the instant to match that misreading. Before
  // this, a show at a venue outside the US opened in the form at 20:00
  // America/Phoenix while the page rendered 04:00 the next day.
  //
  // Going through showTimingInput rather than re-spelling its two fields is
  // what keeps the form and the page from drifting: it carries the
  // `venue?.state ?? show.state` fallback, and the venue.state form field
  // below is seeded from that same value. Spelling only `venue?.state` here
  // would open a venue-less New York show on a Phoenix wall clock while the
  // show page renders it in Eastern.
  const timing = showTimingInput(show)
  const venueTz = resolveShowTimezone(timing.state, timing.timezone)
  const { date, time } = parseISOToDateAndTime(show.event_date, venueTz)

  const artists = billToRows(show)
  return {
    title: show.title || '',
    artists,
    night_kind: show.night_kind || '',
    is_party_night: isPartyNight(show),
    stored_night: {
      has_artists: show.artists.length > 0,
      text_acts: toTextActPayloads(artists),
      night_kind: show.night_kind?.trim() ?? '',
      // The mark itself, which can be left over on a show with an artist.
      is_party_night: Boolean(show.is_party_night),
    },
    venue: {
      // The show's existing venue, addressed by id, which is what lets the
      // state field below be blank: `associateVenues` resolves a venue
      // carrying an id by primary key, and only its (name, city, state)
      // fallback demands a state.
      //
      // The id is not sticky. `ShowForm`'s `handleVenueSelect` sets it to a
      // picked venue and clears it on `VenueInput`'s null signal, which fires
      // on the first keystroke in the venue name field, so an edit that names
      // a different venue resolves that one instead.
      //
      // While the id stands, the payload's name/city/state/address are inert:
      // the by-id branch associates the row and never writes to it. Editing
      // the location fields therefore changes only the SHOW's denormalized
      // city and state, not the venue.
      id: venue?.id,
      name: venue?.name || '',
      // City keeps the show-row fallback and state does not, because only
      // state decides the zone the submit recomposes event_date in. City is
      // still load-bearing on the no-id branch, where `FindOrCreateVenue`
      // matches on (name, city): a wrong one there usually misses and creates
      // a duplicate venue.
      city: venue?.city || show.city || '',
      // `timing.state` verbatim, the invariant `showTimingInput` documents:
      // the submit recomposes event_date from this field, so any spelling that
      // differs from the one the instant was READ in moves the row. Blank for
      // a venue with no state on file, since `venues.state` is NOT NULL and
      // stores `''` rather than null.
      state: timing.state ?? '',
      address: venue?.address || '',
    },
    date,
    time,
    cost: show.price != null ? `$${show.price}` : '',
    door_cost: show.door_price != null ? `$${show.door_price}` : '',
    ages: show.age_requirement || '',
    description: show.description || '',
    image_url: show.image_url || '',
  }
}

/**
 * Parse a cost string (e.g. "$20", "Free", "$12.50", "$12 adv / $18 day of")
 * into a number or undefined.
 *
 * Extracts the first dollar amount from the string. For compound prices like
 * "$12 adv / $18 day of", returns the first price (12). Recognizes "free"
 * (case-insensitive) as 0.
 */
export function parseCost(cost: string): number | undefined {
  if (!cost) return undefined

  // "Free" (case-insensitive) means $0
  if (/^\s*free\s*$/i.test(cost)) return 0

  // Match the first dollar amount: optional "$", then digits with optional decimal
  const match = cost.match(/\$?\s*(\d+(?:\.\d+)?)/)
  if (!match) return undefined

  const parsed = parseFloat(match[1])
  return isNaN(parsed) ? undefined : parsed
}

/**
 * A cost field turned into the EDIT payload's tri-state (PSY-1961): a number
 * writes that number, a blank field RETRACTS a price the form was opened with,
 * and everything else is left out of the payload so the stored value stands.
 *
 * FOR EDIT MODE ONLY. On a create there is nothing to retract, so a blank field
 * stays `undefined` and the key is simply omitted. Using this on the submission
 * payload would send `price: null` for every priceless show and turn an
 * unrecorded price into an asserted absence.
 *
 * IT TAKES THE RAW STRING, because {@link parseCost} returns `undefined` for a
 * blank field AND for any string it cannot read a number out of — "TBA",
 * "donation", "sliding scale", "pwyc", a lone "$". Deciding from the parsed
 * value alone reads "donation" as "delete the price", which is data loss on a
 * free-text field that openly invites non-numeric answers. Unparseable input
 * therefore drops the key: the edit fails to capture what the curator meant,
 * but a price nobody could parse is not evidence that the price is gone.
 *
 * IT TAKES THE STORED VALUE, because a blank field is only evidence of intent
 * when there was something there to remove. `stored` comes from the snapshot the
 * form was seeded with, and the difference matters when that snapshot is STALE:
 * React Query serves show payloads for minutes, so an editor can open a card
 * whose price was recorded after their copy was cached. Without this argument, a
 * TITLE-ONLY edit on that card sends `price: null` and destroys a price its
 * author never saw, never touched, and is not told about.
 *
 * Reading it the other way costs only a NO-OP: a curator who blanks a field the
 * stale snapshot also thought was empty gets no clear, sees the price still
 * sitting there, and tries again. A no-op the user can see beats a deletion they
 * cannot, so the tie breaks toward doing nothing.
 *
 * `!= null`, not truthiness, on the stored value: a show already recorded as
 * FREE stores 0, and blanking that field is a real retraction.
 */
export function priceUpdateValue(
  raw: string,
  parsed: number | undefined,
  stored: number | null | undefined
): number | null | undefined {
  // `parsed !== undefined`, not truthiness: 0 is the price of a free show.
  if (parsed !== undefined) return parsed
  if (raw.trim() !== '') return undefined
  return stored != null ? null : undefined
}

/**
 * Remove an artist at the given index. If the removed artist was the headliner,
 * promote the first remaining artist to headliner. A name-only row holds no
 * bill role, so it is passed over.
 * Returns null if removal would leave zero artists.
 *
 * Promotion only ever assigns the HEADLINER slot. It never rewrites any other
 * role, because losing an act says nothing about what slot the survivors
 * played.
 */
export function removeArtistAtIndex(
  artists: FormArtist[],
  index: number
): FormArtist[] | null {
  if (artists.length <= 1) return null

  const removed = artists[index]
  const wasHeadliner =
    removed?.set_type === 'headliner' && !isNameOnly(removed)
  const remaining = artists.filter((_, i) => i !== index)

  const promoted = remaining.findIndex(row => !isNameOnly(row))
  if (wasHeadliner && promoted !== -1) {
    remaining[promoted] = { ...remaining[promoted], set_type: 'headliner' }
  }

  return remaining
}

/**
 * Determine whether venue location fields are editable.
 *
 * Editable if:
 * 1. No prefilled venue (locks venue selection), AND
 * 2. User is admin (always), OR no venue selected, OR selected venue is unverified
 */
export function isVenueLocationEditable(
  isAdmin: boolean,
  selectedVenue: VenueResponse | null,
  hasPrefilledVenue: boolean
): boolean {
  return !hasPrefilledVenue && (isAdmin || !selectedVenue || !selectedVenue.verified)
}

/**
 * Fold AI-extracted show data into a base set of form values, producing the
 * `defaultValues` ShowForm hands to TanStack Form at mount.
 *
 * This is the calculate-during-render replacement for the old prop-derived
 * `useEffect` (PSY-795): the parent remounts ShowForm via `key` on each new
 * extraction, so seeding `defaultValues` here is the correct one-shot init.
 * Only fields present in the extraction override the base; everything else
 * keeps its base value (so a sparse extraction won't blank out defaults).
 */
export function mergeExtraction(
  base: FormValues,
  extraction: ExtractedShowData | undefined
): FormValues {
  if (!extraction) return base

  const merged: FormValues = { ...base, venue: { ...base.venue } }

  if (extraction.artists.length > 0) {
    merged.artists = extraction.artists.map(a =>
      makeFormArtist({
        // The extraction endpoint normalizes set_type to the vocabulary and
        // leaves it empty when the flyer did not state a slot, so the headliner
        // flag is the fallback rather than an invented support role.
        name: a.matched_name || a.name,
        set_type: resolveFormSetType(a),
        matched_id: a.matched_id,
        instagram_handle: a.matched_id ? undefined : a.instagram_handle,
      })
    )
  }

  if (extraction.venue) {
    const v = extraction.venue
    merged.venue = {
      id: v.matched_id,
      name: v.matched_name || v.name,
      city: v.city || '',
      state: v.state || '',
      address: '',
    }
  }

  if (extraction.date) merged.date = extraction.date
  if (extraction.time) merged.time = extraction.time
  if (extraction.cost) merged.cost = extraction.cost
  if (extraction.door_cost) merged.door_cost = extraction.door_cost
  if (extraction.ages) merged.ages = extraction.ages
  if (extraction.description) merged.description = extraction.description

  return merged
}

/**
 * Derive the selected-venue state for a fresh ShowForm mount from an AI
 * extraction. Returns a VenueResponse only when the extraction matched an
 * existing venue (id + name + slug present) — matched venues are assumed
 * verified, which locks the location fields for non-admins exactly as the old
 * effect did. Returns null for an unmatched / absent venue, which surfaces the
 * "New Venue" banner.
 */
export function extractedVenueToSelected(
  extraction: ExtractedShowData | undefined
): VenueResponse | null {
  const v = extraction?.venue
  if (v?.matched_id && v.matched_name && v.matched_slug) {
    return {
      id: v.matched_id,
      slug: v.matched_slug,
      name: v.matched_name,
      address: null,
      city: v.city || '',
      state: v.state || '',
      verified: true, // matched venues are assumed verified (mirrors prior effect)
    }
  }
  return null
}
