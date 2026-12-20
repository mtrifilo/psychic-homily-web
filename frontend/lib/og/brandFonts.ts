import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { OG_FONT_FAMILY, type OgFont } from './brand'

/**
 * Server-only loader for the share cards' faces. Kept out of `brand.ts`, which
 * page components import for `OG_SIZE` and the colour tokens, so `node:fs`
 * reaches only the card routes. Coverage, subset and weight decisions for these
 * files are documented in the header of `brand.ts`.
 */

/**
 * Family name of the script-coverage fallback.
 *
 * Deliberately NOT part of `OG_FONT_FAMILY`: nothing should ever set this as a
 * `fontFamily`. It is registered only so Satori's cross-family glyph search can
 * find it, which is what keeps a non-Latin name from becoming a Google Fonts
 * request mid-render.
 *
 * Setting it as a `fontFamily` would be actively wrong rather than merely
 * redundant: this face carries no Latin at all, so a card that named it would
 * resolve its ordinary text through the fallback chain instead of directly, and
 * every layout budget in `textFit.ts` is keyed to a `SansFace` that this is not.
 */
const OG_FALLBACK_FAMILY = 'PH Fallback'

/**
 * Cached across requests in the same server process, and deliberately cached as ONE
 * ARRAY rather than as separate buffers.
 *
 * Satori memoizes its parsed font loader in a `WeakMap` keyed on the identity
 * of the array it is handed. Building a fresh array per render therefore misses
 * that cache every single time and re-parses every face, measured at
 * roughly 8–15% of render time, plus ~150KB of buffer churn per request. The
 * same trick is what `@vercel/og` itself uses for its fallback font.
 */
let fontsPromise: Promise<BrandFontSet> | undefined

/**
 * The loaded faces, plus whether script coverage is complete.
 *
 * The two groups fail differently and must not be conflated. Losing a BRAND
 * face is a layout problem: every fit budget on a card is computed from
 * the brand faces' metrics, so the card may overrun. Losing the FALLBACK is a privacy
 * and consistency problem: the card still lays out correctly, but any
 * non-Latin text silently goes back to being fetched from Google mid-render,
 * which is the exact behaviour this module exists to prevent.
 */
export interface BrandFontSet {
  fonts: OgFont[]
  /** True when the script-coverage fallback could not be loaded. */
  fallbackMissing: boolean
}

/**
 * Load the three brand faces and the script-coverage fallback.
 *
 * The cards run on the Node runtime, where `fetch` rejects `file:` URLs, so the
 * faces are read from disk relative to `process.cwd()`, which is the app root
 * under `next start` and in Next's own pattern for Node image routes on Vercel.
 * A wrong root degrades every card to the default face, which the stage check
 * of a card catches at a glance. Each path is a whole string literal at
 * its `readFile` call, which is what lets output file tracing ship the `.ttf`
 * files with every card route (they appear in each route's `.nft.json`). A
 * computed path would drop them from the trace and every card would degrade.
 */
export function loadBrandFonts(): Promise<BrandFontSet> {
  // A rejected promise must not be retained: pinning it would strand every
  // later request in this process on the off-brand fallback card, which is the
  // opposite of what the failure path is for.
  fontsPromise ??= readBrandFonts().catch(error => {
    fontsPromise = undefined
    throw error
  })
  return fontsPromise
}

/**
 * Validate one font file's bytes, failing loudly on anything that is not a
 * real font.
 *
 * A truncated or wrong file would otherwise reach Satori as a typeface, and
 * because the loader memoizes on success, those garbage bytes would be pinned
 * for the life of the process and every later render would fail inside the PNG
 * stream, after the 200 response had already been sent. A read error (a file
 * missing from the deployment) rejects the same way. Better to reject here so
 * the fallback path can run.
 */
async function toFontData(file: string, read: Promise<Buffer>): Promise<ArrayBuffer> {
  const bytes = await read
  // Copied out: a small Buffer may be a view into Node's shared allocation pool.
  const data = bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.byteLength) as ArrayBuffer
  // Every TrueType/OpenType file opens with one of these sfnt version tags.
  const tag = data.byteLength >= 4 ? new DataView(data).getUint32(0) : 0
  if (tag !== 0x00010000 && tag !== 0x4f54544f && tag !== 0x74727565) {
    throw new Error(`OG font asset ${file} is not a font (tag ${tag.toString(16)})`)
  }
  return data
}

async function readBrandFonts(): Promise<BrandFontSet> {
  const root = process.cwd()

  // The brand faces are REQUIRED: every fit budget on a card is derived from
  // their metrics, so a card without them is measured against the wrong numbers.
  // Losing one is worth failing the whole load for.
  const brand = Promise.all([
    toFontData(
      'SchibstedGrotesk-Bold.ttf',
      readFile(join(root, 'lib/og/fonts/SchibstedGrotesk-Bold.ttf'))
    ),
    toFontData(
      'SchibstedGrotesk-Regular.ttf',
      readFile(join(root, 'lib/og/fonts/SchibstedGrotesk-Regular.ttf'))
    ),
    toFontData(
      'GolosText-Regular.ttf',
      readFile(join(root, 'lib/og/fonts/GolosText-Regular.ttf'))
    ),
  ])

  // The fallback is ADDITIVE (it only ever adds glyph coverage), so it must not
  // be able to take the brand faces down with it. Sharing one `Promise.all`
  // would mean a bad fallback asset dropped every face and rendered every card,
  // Latin included, in Satori's default typeface: strictly worse than the
  // coverage gap it was trying to report.
  const fallback = toFontData(
    'NotoSans-Regular.ttf',
    readFile(join(root, 'lib/og/fonts/NotoSans-Regular.ttf'))
  ).catch(() => null)

  const [[bold, regular, data], fallbackFace] = await Promise.all([brand, fallback])

  // Order matters: Satori searches the requested family first and then every
  // other family in THIS order, so the brand faces must precede the fallback.
  // Nothing depends on it TODAY (the fallback carries no Latin, so there is no
  // glyph both could serve), but that is a property of the current subset, not
  // of the design. Anyone who widens the fallback to overlap Latin would
  // otherwise silently start drawing brand text in Noto Sans.
  const fonts: OgFont[] = [
    { name: OG_FONT_FAMILY.sans, data: bold, weight: 700, style: 'normal' },
    { name: OG_FONT_FAMILY.sans, data: regular, weight: 400, style: 'normal' },
    { name: OG_FONT_FAMILY.data, data, weight: 400, style: 'normal' },
  ]

  // Registered at 400 only. Satori resolves weight WITHIN a family, so this one
  // face answers every request against it, including the 700 the card sets on
  // its headline, which is drawn at regular weight. See the WEIGHT note in
  // `brand.ts`.
  if (fallbackFace) {
    fonts.push({ name: OG_FALLBACK_FAMILY, data: fallbackFace, weight: 400, style: 'normal' })
  }

  return { fonts, fallbackMissing: fallbackFace === null }
}
