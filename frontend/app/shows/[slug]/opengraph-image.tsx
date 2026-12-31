import type { ReactElement } from 'react'
import { ImageResponse } from 'next/og'
import * as Sentry from '@sentry/nextjs'
import { API_BASE_URL } from '@/lib/api-base'
import { reportServerFetchFailure } from '@/lib/ssr/reportServerFetchFailure'
import { serverReadHeaders } from '@/lib/ssr/serverReadHeaders'
import { showPageDateLong } from '@/features/shows/showPageDate'
import { showHeadline, showLeadName } from '@/features/shows/billView'
import type { ShowTextAct } from '@/features/shows/types'
import {
  OG_COLORS,
  OG_CONTENT_TYPE,
  OG_FONT_FAMILY,
  OG_SIZE,
} from '@/lib/og/brand'
import {
  OG_FALLBACK_CACHE_SECONDS,
  loadBrandFontsOrDefault,
  ogCacheControl,
  ogFallbackCard,
} from '@/lib/og/response'
import { drawCard } from '@/lib/og/drawCard'
import { isShowCardSettled } from '@/lib/og/settled'
import { getShowLifecycleState } from '@/lib/utils/showTiming'
import { saysSoldOut } from '@/features/shows/components/showSaleState'
import { loadRemoteImage } from '@/lib/og/remoteImage'
import {
  CONTENT_WIDTH,
  DATE_ROW_GAP,
  DATE_SIZE,
  DOMAIN_SIZE,
  HEADLINE_GAP,
  PAD_X,
  PAD_Y,
  PLATE_BOX_HEIGHT,
  PLATE_BOX_WIDTH,
  PLATE_GAP,
  SOLD_OUT_PAD_X,
  SOLD_OUT_SIZE,
  SOLD_OUT_TRACKING,
  SUPPORT_SIZE,
  TEXT_WIDTH_WITH_PLATE,
  TITLE_LINE_HEIGHT,
  TITLE_SIZE_MAX,
  VENUE_MAX_WIDTH,
  WORDMARK,
  buildVenueLine,
  fitPlate,
  fitTitleSize,
  fitVenueSize,
  venueOverflows,
} from '@/features/shows/showOgLayout'

export const alt = 'Show details'
export const size = OG_SIZE
export const contentType = OG_CONTENT_TYPE

/**
 * Retuned for the size this card is actually consumed at.
 *
 * A 1200×630 card renders about 300px wide in an iMessage bubble or a Discord
 * embed — a 4× downscale — and group chats are the highest-intent surface for
 * live music, so that is the size the hierarchy has to survive. The previous
 * tuning put three elements under 7px effective: the support act at 6.5px, and
 * the city and domain both at 5.5px.
 *
 * The structural fix is removing an element rather than shrinking everything to
 * fit: the city is folded into the venue line.
 *
 * Geometry and the fit rules live in `showOgLayout`, free of `next/og`, so the
 * budgets can be unit-tested against the values the card actually uses.
 */
interface ShowData {
  id: number
  title?: string
  event_date: string
  /**
   * The show's OWN state, the fallback when it has no venue row. Omitting it
   * does not fail — it silently resolves to the default timezone, putting this
   * card on a different calendar than the page it unfurls.
   */
  state?: string | null
  is_sold_out: boolean
  is_cancelled: boolean
  image_url?: string | null
  venues: Array<{ name: string; city: string; state: string; timezone?: string | null }>
  artists: Array<{ name: string; is_headliner?: boolean | null }>
  text_acts?: ShowTextAct[] | null
}

export default async function Image({ params }: { params: Promise<{ slug: string }> }) {
  const { slug } = await params

  const [{ fonts, degraded }, show] = await Promise.all([
    loadBrandFontsOrDefault(),
    fetchShow(slug),
  ])

  if (!show) return ogFallbackCard(fonts)

  // Sequential rather than parallel with the show fetch, because the URL to
  // fetch comes out of it. Bounded by `loadRemoteImage`'s own deadline.
  const flyer = await loadRemoteImage(show.image_url)
  // One nullable value for "there is a flyer", carrying everything drawing it
  // needs. Two (the bytes and the geometry) would have to be re-narrowed
  // together at every use.
  const plate =
    flyer.status === 'ok'
      ? { ...fitPlate(flyer.image.width, flyer.image.height), src: flyer.image.data }
      : null
  // Only a TRANSIENT failure shortens the cache window. A rejected flyer — an
  // `http:` URL, a WebP, an oversized scan — is a permanent fact about the row,
  // and holding those cards at 60s would re-render them forever. See
  // `FlyerOutcome`.
  let holdSeconds = flyer.status === 'unavailable' ? OG_FALLBACK_CACHE_SECONDS : null

  // A rejection is the one flyer outcome worth reporting. Network failures are
  // data quality — a dead Instagram link is not an incident, and reporting them
  // would be one event per unfurl per stale row. A REJECTED url is different:
  // the set includes "named a blocked host", and without this line a campaign
  // walking internal address space through this route is entirely invisible.
  // The hostname is recorded, never the full URL.
  if (flyer.status === 'rejected') {
    Sentry.captureMessage('Show OG: flyer url rejected', {
      level: 'info',
      tags: { service: 'og-image' },
      extra: { slug, host: hostOf(show.image_url) },
    })
  }

  if (plate) {
    // The flyer is a stranger's file: `image_url` is writable by any
    // email-verified user, and one that sizes cleanly here can still throw in
    // the renderer or keep it busy. So this card is drawn on a thread that can
    // be stopped, and the answer to any failure is the card without the flyer.
    const card = buildCard(show, plate, degraded, holdSeconds)
    const drawn = await drawCard(card.element, { ...OG_SIZE, fonts }, `${show.id} ${show.image_url}`)
    if (drawn.status === 'drawn') {
      return new Response(drawn.png, {
        status: 200,
        headers: {
          'content-type': OG_CONTENT_TYPE,
          // How close real flyers come to `DRAW_LIMIT_MS` where this runs.
          'server-timing': `flyer-draw;dur=${Math.round(drawn.ms)}`,
          ...card.headers,
        },
      })
    }
    Sentry.captureMessage('Show OG: flyer not drawn, falling back to the text card', {
      level: drawn.status === 'failed' ? 'error' : 'warning',
      tags: { service: 'og-image', outcome: drawn.status },
      extra: {
        slug,
        host: hostOf(show.image_url),
        ...(drawn.status === 'failed' ? { error: String(drawn.error) } : {}),
      },
    })
    holdSeconds = drawn.status === 'slow' ? drawn.retryInSeconds : OG_FALLBACK_CACHE_SECONDS
  }

  const card = buildCard(show, null, degraded, holdSeconds)
  // Satori can throw while the body is STREAMED, which is after `ImageResponse`
  // has already been constructed and returned, past every try/catch the route
  // could wrap around it. Materialising the body is what turns that into a
  // catchable error.
  return (
    (await materialize(
      new ImageResponse(card.element, { ...OG_SIZE, fonts, headers: card.headers })
    )) ?? ogFallbackCard(fonts)
  )
}

/**
 * Read an `ImageResponse` to completion so a streaming failure becomes a value.
 *
 * Costs buffering one 1200×630 PNG — a few hundred KB — which is the price of
 * the route being able to honour its own never-5xx contract.
 */
async function materialize(response: ImageResponse): Promise<Response | null> {
  try {
    const body = await response.arrayBuffer()
    return new Response(body, { status: 200, headers: response.headers })
  } catch (error) {
    Sentry.captureException(error, { tags: { service: 'og-image', stage: 'rasterise' } })
    return null
  }
}

interface Plate {
  width: number
  height: number
  src: ArrayBuffer
}

/** Host only — the path of a submitted URL is not ours to put in telemetry. */
function hostOf(raw: string | null | undefined): string {
  if (!raw) return ''
  try {
    return new URL(raw).host
  } catch {
    return 'unparseable'
  }
}

/** `holdSeconds` is set when the card lacks a flyer it may get back. */
function buildCard(
  show: ShowData,
  plate: Plate | null,
  degraded: boolean,
  holdSeconds: number | null
): { element: ReactElement; headers: Record<string, string> } {
  // The text column narrows only when there is actually a plate beside it, so a
  // flyer-less show renders exactly the card it rendered before.
  const textWidth = plate ? TEXT_WIDTH_WITH_PLATE : CONTENT_WIDTH

  const headliner = showLeadName(show)
  const venue = show.venues?.[0]
  const venueName = venue?.name || 'TBA'
  // Which calendar this show is on, derived ONCE and shared by the three
  // things that need it: the printed date, the cache window, and the sold-out
  // badge. Spelled out separately they can disagree, and a card that judges
  // the show differently than the page it unfurls contradicts it. Mirrors
  // `showTimingInput`, fallback included.
  const showTiming = {
    eventDate: show.event_date,
    state: venue?.state ?? show.state,
    timezone: venue?.timezone,
  }
  // The shared formatter, not a local copy: the card states the same day the
  // page states, marked the same way when the zone is a guess. Abbreviating
  // beside a plate is a fit decision; `showOgLayout.test.ts` holds the widths
  // that make the long form wrap in the narrow column.
  const showDate = showPageDateLong(
    show.event_date,
    showTiming.state,
    showTiming.timezone,
    Boolean(plate)
  )
  const displayTitle = showHeadline(show)
  const otherArtists = show.artists?.filter(a => a.name !== headliner).map(a => a.name)

  // City folded into the venue line — the structural change. At 300px a
  // separate city line was 5.5px, i.e. decoration that was carrying meaning.
  const venueLine = buildVenueLine(venueName, venue?.city, venue?.state)

  const titleSize = fitTitleSize(displayTitle, textWidth)
  // Beside a plate the footer STACKS, so the venue line gets the whole column
  // rather than sharing a row with the wordmark — kept inline it would have
  // ~267px of a 640px column, and an ordinary venue name would clip on every
  // single flyer card. See TEXT_WIDTH_WITH_PLATE.
  //
  // This ternary and the footer's `flexDirection` ternary below are ONE
  // decision expressed twice; they must move together.
  const venueBudget = plate ? textWidth : VENUE_MAX_WIDTH
  const venueSize = fitVenueSize(venueLine, venueBudget)
  // Past the minimum size the line still overruns. It must CLIP rather than
  // run under the wordmark and push it off the canvas — the two elements this
  // retune exists to make legible are the two that would be destroyed.
  const venueClips = venueOverflows(venueLine, venueBudget)

  // Paint order is CONDITIONAL, and both orders are deliberate.
  //
  // Satori paints in document order. Declared before an opaque plate the wash
  // would be painted UNDER it and vanish over the left third of the card,
  // losing the single most load-bearing fact on it — so the plate card puts it
  // last. But moving it last unconditionally also changes the FLYER-LESS card,
  // where the wash previously sat behind the title and now tints its glyphs.
  // That card is supposed to be untouched by this change, so it keeps the
  // original order.
  const cancelledOverlay = show.is_cancelled ? (
    <div
      style={{
        position: 'absolute',
        top: 0,
        // Confined to the TEXT COLUMN when there is a plate. The wash is tuned
        // for 0.3 opacity over the flat brand background; over a gig poster —
        // dark, high-detail, usually red and black — the glyphs that land on it
        // are barely readable, and "cancelled" is the one fact on this card a
        // reader must not miss. Full width otherwise, as before.
        left: plate ? PAD_X + PLATE_BOX_WIDTH + PLATE_GAP : 0,
        right: 0,
        bottom: 0,
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
      }}
    >
      <div
        style={{
          color: OG_COLORS.destructive,
          fontFamily: OG_FONT_FAMILY.sans,
          fontSize: 96,
          fontWeight: 700,
          letterSpacing: '0.1em',
          opacity: 0.3,
          transform: 'rotate(-15deg)',
        }}
      >
        CANCELLED
      </div>
    </div>
  ) : null

  // Hoisted out of the `headers` block below only because the card's JSX sits
  // between here and there. The rule itself lives in `lib/og/response` so it can
  // be tested: every card rendered under vitest is `degraded` and takes the
  // short window before this branch is reached.
  const settled = isShowCardSettled(showTiming)

  return {
    element: (
      <div
        style={{
          width: '100%',
          height: '100%',
          display: 'flex',
          flexDirection: 'row',
          alignItems: 'stretch',
          // Conditional, and MEASURED rather than reasoned about. The tempting
          // claim — "without a plate this row has one in-flow child, so a gap
          // between one child is nothing" — is false: with the absolute
          // CANCELLED overlay as a sibling, Yoga reserves the gap anyway, and a
          // cancelled flyer-less card lost exactly PLATE_GAP off its right
          // edge. Every fit budget on that card is computed for CONTENT_WIDTH,
          // so the column silently became 40px narrower than the numbers the
          // text was measured against.
          gap: plate ? PLATE_GAP : 0,
          backgroundColor: OG_COLORS.background,
          padding: `${PAD_Y}px ${PAD_X}px`,
          position: 'relative',
        }}
      >
        {!plate && cancelledOverlay}
        {/* The plate: a fixed band, with the artwork letterboxed inside it at
            its own ratio. Fixed rather than shrink-to-fit so the text column's
            width — and therefore every fit budget above — is the same number
            for a portrait poster and a landscape one. */}
        {plate && (
          <div
            style={{
              display: 'flex',
              width: PLATE_BOX_WIDTH,
              height: PLATE_BOX_HEIGHT,
              flexShrink: 0,
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            {/* A bare <img> on purpose: Satori renders this, not the browser,
                so next/image has no meaning inside an OG card. */}
            <img
              /* Raw bytes, not a data URI — see `RemoteImage.data`. Satori's
                 resolver takes an ArrayBuffer here; React's DOM typings only
                 know about the browser's string `src`, hence the cast. */
              src={plate.src as unknown as string}
              alt=""
              width={plate.width}
              height={plate.height}
              style={{ borderRadius: 8 }}
            />
          </div>
        )}

        <div
          style={{
            display: 'flex',
            flexDirection: 'column',
            justifyContent: 'space-between',
            flex: 1,
            // Without this the column takes its intrinsic content width and
            // pushes the plate off the canvas instead of wrapping its own text.
            minWidth: 0,
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: DATE_ROW_GAP }}>
            <div
              style={{
                display: 'flex',
                fontFamily: OG_FONT_FAMILY.data,
                fontSize: DATE_SIZE,
                color: OG_COLORS.primary,
              }}
            >
              {showDate}
            </div>
            {/* Through the page's own rule, so the unfurl cannot make a claim
                the page it links to has withdrawn. A settled card holds for a
                day with an equal stale-while-revalidate window, so a wrong
                badge here outlives a correction rather than trailing it. */}
            {saysSoldOut(show, getShowLifecycleState(showTiming)) && (
              <div
                style={{
                  display: 'flex',
                  fontFamily: OG_FONT_FAMILY.sans,
                  fontWeight: 700,
                  backgroundColor: OG_COLORS.destructive,
                  color: OG_COLORS.destructiveForeground,
                  fontSize: SOLD_OUT_SIZE,
                  padding: `4px ${SOLD_OUT_PAD_X}px`,
                  borderRadius: 6,
                  letterSpacing: `${SOLD_OUT_TRACKING}em`,
                }}
              >
                SOLD OUT
              </div>
            )}
          </div>

          {/* Clipped rather than allowed to bleed: the title is measured, but a
              script outside the font subset cannot be measured exactly. */}
          {/* `flex: 1, minHeight: 0` is what makes the clip real. Without a
              basis this box is content-driven, so `overflow: hidden` never
              clipped vertically — a very long title simply grew the box and
              pushed the venue and wordmark off the canvas entirely. Titles are
              VARCHAR(500) in the schema and the discovery pipeline writes them
              without the handlers' 255 cap, so this is a reachable input. */}
          <div
            style={{
              display: 'flex',
              flexDirection: 'column',
              gap: HEADLINE_GAP,
              flex: 1,
              minHeight: 0,
              justifyContent: 'center',
              overflow: 'hidden',
            }}
          >
            <div
              style={{
                display: 'flex',
                fontFamily: OG_FONT_FAMILY.sans,
                fontWeight: 700,
                fontSize: titleSize,
                lineHeight: `${Math.round((TITLE_LINE_HEIGHT / TITLE_SIZE_MAX) * titleSize)}px`,
                color: OG_COLORS.foreground,
              }}
            >
              {displayTitle}
            </div>
            {otherArtists && otherArtists.length > 0 && (
              <div
                style={{
                  display: 'flex',
                  fontFamily: OG_FONT_FAMILY.sans,
                  fontWeight: 400,
                  fontSize: SUPPORT_SIZE,
                  color: OG_COLORS.mutedForeground,
                }}
              >
                with {otherArtists.slice(0, 4).join(', ')}
                {otherArtists.length > 4 ? ` + ${otherArtists.length - 4} more` : ''}
              </div>
            )}
          </div>

          {/* Two whole shapes rather than four coupled ternaries: the wordmark
              costs ~296px in the data face, which the 640px plate column cannot spare
              beside a venue line, so beside a plate the footer stacks. */}
          <div
            style={{
              display: 'flex',
              overflow: 'hidden',
              ...(plate
                ? {
                    flexDirection: 'column',
                    justifyContent: 'flex-end',
                    alignItems: 'flex-start',
                    gap: 8,
                  }
                : {
                    flexDirection: 'row',
                    justifyContent: 'space-between',
                    alignItems: 'flex-end',
                  }),
            }}
          >
            <div
              style={{
                display: 'flex',
                fontFamily: OG_FONT_FAMILY.sans,
                // 400, not the design's Medium: no 500 instance ships (see
                // the WEIGHTS note in `lib/og/brand.ts`), and
                // `fitVenueSize` measures this line against the 400 table.
                fontWeight: 400,
                fontSize: venueSize,
                color: OG_COLORS.foreground,
                whiteSpace: 'nowrap',
                ...(venueClips ? { minWidth: 0, overflow: 'hidden' } : {}),
              }}
            >
              {venueLine}
            </div>
            <div
              style={{
                display: 'flex',
                fontFamily: OG_FONT_FAMILY.data,
                fontSize: DOMAIN_SIZE,
                color: OG_COLORS.primary,
                whiteSpace: 'nowrap',
                // Past the venue's minimum size the row is over budget, and
                // `space-between` would push the RIGHT-hand element out. The
                // wordmark is the one thing that must never be what disappears.
                flexShrink: 0,
              }}
            >
              {WORDMARK}
            </div>
          </div>
        </div>

        {plate && cancelledOverlay}
      </div>
    ),
    // Same rule the weekly card writes down: anything that can STILL CHANGE
    // gets the short window; only genuinely settled content caches hard. A
    // show that has not happened yet can be cancelled or sell out from the
    // admin at any moment, and `ogCacheControl` sets stale-while-revalidate
    // equal to s-maxage — so an hour here would mean up to two hours of
    // serving a card that says a sold-out show is available.
    //
    // A card drawn without the brand fonts is held shorter still: its fit
    // budgets assumed the brand faces' metrics, so it may be visually wrong. A card
    // whose flyer is missing for now is an incomplete render, not a settled one,
    // and says itself how long it may stand.
    headers: {
      'cache-control': ogCacheControl(
        degraded
          ? OG_FALLBACK_CACHE_SECONDS
          : (holdSeconds ?? (settled ? SETTLED_REVALIDATE : LIVE_REVALIDATE))
      ),
    },
  }
}

/** A show that has not happened yet can be cancelled or sell out at any time. */
const LIVE_REVALIDATE = 900
/** Once it is past, nothing about it changes. */
const SETTLED_REVALIDATE = 86400
/** The data fetch cannot know which it is, so it always asks for the fresh one. */
const SHOW_REVALIDATE = LIVE_REVALIDATE

/**
 * Deliberate fail-open, classified during the PSY-1630 sweep: every failure
 * here returns null and the route falls through to the branded fallback card.
 * An OG image that renders generically is better than a share preview that
 * errors, and there is no reader-visible content behind this to protect.
 */
async function fetchShow(slug: string): Promise<ShowData | null> {
  try {
    const res = await fetch(`${API_BASE_URL}/shows/${encodeURIComponent(slug)}`, {
      headers: serverReadHeaders(),
      next: { revalidate: SHOW_REVALIDATE },
    })
    // `await` inside the try is load-bearing: `return res.json()` would adopt
    // the promise after the block exits, so a malformed body would reject past
    // this catch and 500 the route instead of reaching the fallback card.
    if (res.ok) return asShow(await res.json())
    reportServerFetchFailure({
      response: res,
      service: 'og-image',
      pathFamily: '/shows/{slug}',
      notFoundIsAnswer: true,
      context: { slug },
    })
  } catch (error) {
    Sentry.captureException(error, {
      tags: { service: 'og-image' },
      extra: { slug },
    })
  }
  return null
}

/**
 * A 200 is not proof of the right shape. `event_date` goes straight into date
 * maths that throws on `undefined`, so a redirect or an error page served with
 * 200 would 500 the route rather than reaching the fallback card.
 */
function asShow(body: unknown): ShowData | null {
  const show = body as ShowData | null
  if (!show || typeof show !== 'object') return null
  if (typeof show.event_date !== 'string') return null
  // A string is not enough: `event_date: "n/a"` passes a typeof check and then
  // renders the literal "Invalid Date" as the card's date line — the exact
  // wrong-but-plausible outcome this guard exists to prevent.
  if (Number.isNaN(new Date(show.event_date).getTime())) return null
  return show
}
