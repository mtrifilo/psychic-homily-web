import { describe, it, expect } from 'vitest'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative, sep } from 'node:path'

/**
 * The drift guard for the auth gate.
 *
 * The sign-in destination is one formula in one place. A second copy of it is
 * free to disagree with the first, and the disagreement is invisible on any
 * page that carries no query string, so this refuses the copy rather than
 * waiting for the divergence.
 *
 * Three things are refused outside the owners below:
 *   - a hand-built `/auth?returnTo=` href, which is `buildAuthHref`'s job
 *   - a bare `'/auth'` string, whether pushed, redirected or handed to an
 *     `href`, which is a sign-in route written without the destination the
 *     reader came from. `AUTH_PATH` is the spelling for a site that genuinely
 *     has no destination to carry.
 *   - an import of `buildAuthHref` from anywhere but the small set of files
 *     that legitimately compose an href themselves. That is the rule the other
 *     two cannot express: `buildAuthHref(pathname)` inside a click handler is
 *     the query-string loss this family exists to fix, and it names neither
 *     forbidden string.
 *
 * The intent that opens Create account has a stricter rule, because a link a
 * reader follows on purpose to sign in must keep opening Sign in. Each of
 * these is pinned to an exact set of files, owners of the rules above
 * included, so a new file naming one fails and so does an owner that stops:
 *   - `buildGatedAuthHref`: `lib/auth-href.ts` and `useAuthGatedAction`
 *   - `AUTH_INTENT_PARAM`: `lib/auth-href.ts` (it is also unexported)
 *   - the parameter spelled out, as `?intent=` / `&intent=` or as a quoted
 *     `'intent'`: `lib/auth-href.ts` (an unquoted object key is not caught)
 * The last rule covers every route, not only `/auth`: a route that needs an
 * `intent` parameter of its own is added to it deliberately. A helper added
 * inside `lib/auth-href.ts` that wraps `buildGatedAuthHref` is not caught.
 *
 * The `tab=signup` parameter, the other arrival that opens Create account,
 * belongs to the home hero's sign-up nudge alone:
 *   - `buildSignupTabAuthHref`: `lib/auth-href.ts` and `HomeHero.tsx`
 *   - `AUTH_TAB_PARAM`: `lib/auth-href.ts` (it is also unexported)
 *   - the value spelled out, as `tab=signup` after `?`, `&` or a quote, as a
 *     quoted `'tab', 'signup'` pair, or as a `tab: 'signup'` object entry (a
 *     URLSearchParams init or a Link `query`): nowhere, since
 *     `lib/auth-href.ts` builds it from its constants. Other routes' own
 *     `?tab=` values are not caught, and neither is a value split across two
 *     statements or assembled from a variable.
 *
 * The action a signed-out press leaves to be finished after sign-in has one
 * recorder and one taker, so a control cannot grow a second mechanism beside
 * the first and finish the same press twice:
 *   - `recordPendingAction` and `takePendingAction`: `pendingGatedAction.ts`
 *     and `useAuthGatedAction`
 *   - `clearPendingAction`: those two and `useAuth.ts`, where a session ends
 *   - `followPendingAction`, which forgets an abandoned one:
 *     `pendingGatedAction.ts` and `PendingActionTrip`, which the root layout's
 *     providers mount once
 *   - the storage key spelled out: `pendingGatedAction.ts`
 *
 * What became of it reaches the viewer only through the hook's `note`, and a
 * control that ignores it hides a refusal without anything failing. So every
 * file that calls the hook is listed below by how it tells them, and is
 * covered, control by control, in `gatedActionReplay.test.tsx`.
 *
 * Every file outside the owners that names a sign-in href (a builder, a hook's
 * href, `AUTH_PATH` or `SIGN_IN_HREF` as an `href`) also names
 * `AUTH_LINK_REL`, the `rel` those anchors carry. The check is per file, so a
 * second anchor in a file that already names it is not caught.
 *
 * The pending half of the rule cannot be caught by grep (a component may read
 * `authStatus === 'pending'` for perfectly good rendering reasons), so it is
 * pinned by `useAuthGatedAction.test.tsx` and `useAuthRouteGuard.test.tsx`
 * instead. What this file guarantees is that there is only one place for it
 * to live.
 */

const ROOT = join(import.meta.dirname, '..', '..', '..')
const SCANNED_DIRS = ['app', 'components', 'features', 'lib']

// The modules that OWN a sign-in destination. Everything else asks them.
const OWNERS = new Set(
  [
    'lib/auth-href.ts',
    'lib/hooks/common/useAuthGatedAction.ts',
    'lib/hooks/common/useAuthRouteGuard.ts',
    // The inverse of the contract: it reads returnTo back out and decides
    // whether to trust it, so it names the same route on purpose.
    'app/auth/auth-redirect-utils.ts',
  ].map(p => p.split('/').join(sep))
)

const SKIPPED_DIR_NAMES = new Set(['node_modules', '.next', 'e2e', 'e2e-hydration'])

// `app/auth/**` is the sign-in surface itself. A returnTo naming one of those
// routes is discarded by `sanitizeReturnTo`, so their own recovery links go to
// a bare /auth on purpose.
const AUTH_SURFACE_PREFIX = join('app', 'auth') + sep

// The files that compose a sign-in href themselves rather than asking a hook.
// Every one is a RENDER-time link, where `currentLocationReturnTo` cannot read
// a query string, and each is here for one of two reasons: it sends the reader
// back to wherever they are (the pathname, the best a render can do), or it
// names a FIXED destination that is not the current page at all. A click
// handler is neither, and belongs in `useAuthGatedAction`. Adding a name here
// is the deliberate act this list exists to require.
const AUTH_HREF_COMPOSERS = new Set(
  [
    // Back to the current pathname.
    'features/auth/components/SignInPrompt.tsx',
    'features/collections/components/saved-shows-calendar/CalendarEmailStepsAction.tsx',
    'components/layout/nav/UserMenu.tsx',
    'components/layout/nav/BottomTabBar.tsx',
    // A fixed destination, resolved at module scope.
    'app/shows/submit/page.tsx',
    'app/verify-email/page.tsx',
    // A fixed destination handed in as a prop: the interstitial's primary
    // destination (the task the signup started from, else the browse listing).
    // The current page is /auth itself, so the hooks' current-location href
    // would carry no returnTo at all.
    'app/auth/_components/check-inbox-interstitial.tsx',
  ].map(f => f.split('/').join(sep))
)

// Prose is not code. Both halves of this contract are described in doc
// comments that quote the very spellings under test, and a scan that counted
// those would be a scan nobody could keep green. The `:` guard keeps a `//`
// inside a URL literal from swallowing the rest of its line. One pass over both
// kinds, so a `/*` inside a line comment does not open a block.
function stripComments(source: string): string {
  return source.replace(/\/\*[\s\S]*?\*\/|(^|[^:])\/\/.*$/gm, '$1')
}

function sourceFiles(dir: string): string[] {
  const out: string[] = []
  for (const entry of readdirSync(dir)) {
    if (SKIPPED_DIR_NAMES.has(entry)) continue
    const full = join(dir, entry)
    if (statSync(full).isDirectory()) {
      out.push(...sourceFiles(full))
      continue
    }
    if (!/\.tsx?$/.test(entry)) continue
    // Test files describe the behaviour rather than implementing it, so they
    // are allowed to name the destinations they assert on.
    if (/\.test\.tsx?$/.test(entry)) continue
    out.push(full)
  }
  return out
}

// Read once for the whole file: every assertion below is a pattern over the
// same comment-stripped sources.
const SOURCES = SCANNED_DIRS.flatMap(dir => sourceFiles(join(ROOT, dir))).map(
  file => ({
    rel: relative(ROOT, file),
    code: stripComments(readFileSync(file, 'utf8')),
  })
)

function filesMatching(pattern: RegExp): string[] {
  return SOURCES.filter(source => pattern.test(source.code))
    .map(source => source.rel)
    .sort()
}

function offenders(pattern: RegExp): string[] {
  return filesMatching(pattern).filter(rel => !OWNERS.has(rel))
}

// The only files that may name the gated-arrival builder: its definition and
// its one caller.
const GATED_INTENT_SETTERS = [
  'lib/auth-href.ts',
  'lib/hooks/common/useAuthGatedAction.ts',
].map(p => p.split('/').join(sep))

// The only files that may name the sign-up-tab builder: its definition and
// the home hero's sign-up nudge.
const SIGNUP_TAB_SETTERS = [
  'features/home/components/HomeHero.tsx',
  'lib/auth-href.ts',
].map(p => p.split('/').join(sep))

// Controls that render the hook's `note` with `<GatedActionNote>`.
const CONTROLS_WITH_NOTE = [
  'components/shared/FollowButton.tsx',
  'components/shared/ReleaseSaveButton.tsx',
  'components/shared/SaveButton.tsx',
  'features/collections/components/CollectionDetail.tsx',
  'features/notifications/components/NotifyMeButton.tsx',
  'features/profile/components/UserFollowButton.tsx',
  'features/scenes/components/VenuePanel.tsx',
].map(p => p.split('/').join(sep))

// Controls whose action opens a dialog or a list. Opening it is the outcome,
// and it cannot be refused, so there is nothing for a note to say.
const CONTROLS_THAT_OPEN = [
  'components/shared/AddToCollectionButton.tsx',
  'features/shows/components/ReportShowButton.tsx',
].map(p => p.split('/').join(sep))

describe('auth gate ownership', () => {
  it('has exactly one builder for the /auth?returnTo= href', () => {
    // Compose the href through `buildAuthHref`, and get the destination from
    // `useAuthGatedAction` (a control) or `useAuthRouteGuard` (a page).
    expect(offenders(/\/auth\?returnTo=/)).toEqual([])
  })

  it('has no component naming a bare /auth of its own', () => {
    // Covers `router.push('/auth')`, `redirect('/auth')` and `href="/auth"`
    // alike: a sign-in route with no way back to the page the reader was on.
    // `AUTH_PATH` is how a site with genuinely nowhere to return says so.
    const bare = offenders(/['"`]\/auth['"`]/).filter(
      rel => !rel.startsWith(AUTH_SURFACE_PREFIX)
    )
    expect(bare).toEqual([])
  })

  it('keeps href composition to the render-time links that need it', () => {
    const composers = offenders(/\bbuildAuthHref\b/).filter(
      rel => !AUTH_HREF_COMPOSERS.has(rel)
    )
    expect(composers).toEqual([])
  })

  it('gives every file that renders a sign-in href the sign-in link rel', () => {
    const withoutRel = offenders(
      /\b(buildAuthHref|buildReauthHref|buildSignupTabAuthHref|buildSignInHrefForHere|signInHref|createAccountHref)\b|href=\{(AUTH_PATH|SIGN_IN_HREF)\}/
    ).filter(file => !SOURCES.some(s => s.rel === file && /\bAUTH_LINK_REL\b/.test(s.code)))
    expect(withoutRel).toEqual([])
  })

  it('builds the gated href in the gated-action hook and nowhere else', () => {
    expect(filesMatching(/\bbuildGatedAuthHref\b/)).toEqual(
      GATED_INTENT_SETTERS
    )
  })

  it('keeps the intent parameter name inside the module that owns it', () => {
    expect(filesMatching(/\bAUTH_INTENT_PARAM\b/)).toEqual([
      ['lib', 'auth-href.ts'].join(sep),
    ])
  })

  it('builds the sign-up-tab href in the home hero and nowhere else', () => {
    expect(filesMatching(/\bbuildSignupTabAuthHref\b/)).toEqual(
      SIGNUP_TAB_SETTERS
    )
  })

  it('keeps the tab parameter name inside the module that owns it', () => {
    expect(filesMatching(/\bAUTH_TAB_PARAM\b/)).toEqual([
      ['lib', 'auth-href.ts'].join(sep),
    ])
  })

  it('spells the sign-up tab value nowhere', () => {
    expect(
      filesMatching(
        /[?&'"`]tab=signup\b|['"`]tab['"`]\s*,\s*['"`]signup['"`]|\btab['"`]?\s*:\s*['"`]signup['"`]/
      )
    ).toEqual([])
  })

  it('spells the intent parameter nowhere but the module that owns it', () => {
    // A written-out `?intent=` / `&intent=`, or `'intent'` as a quoted string
    // (a quoted URLSearchParams or object key), in any scanned file. An
    // unquoted object key (`{ intent: 'save' }`, `{ intent }`) is not caught.
    expect(filesMatching(/[?&]intent=|['"`]intent['"`]/)).toEqual([
      ['lib', 'auth-href.ts'].join(sep),
    ])
  })

  it('records and takes a pending action in the gated-action hook alone', () => {
    const mechanism = [
      'lib/hooks/common/pendingGatedAction.ts',
      'lib/hooks/common/useAuthGatedAction.ts',
    ].map(p => p.split('/').join(sep))

    expect(filesMatching(/\brecordPendingAction\b/)).toEqual(mechanism)
    expect(filesMatching(/\btakePendingAction\b/)).toEqual(mechanism)
    expect(filesMatching(/\bclearPendingAction\b/)).toEqual([
      ['features', 'auth', 'hooks', 'useAuth.ts'].join(sep),
      ...mechanism,
    ])
    expect(filesMatching(/ph-pending-gated-action/)).toEqual([mechanism[0]])
    expect(filesMatching(/\bfollowPendingAction\b/)).toEqual([
      ['components', 'layout', 'PendingActionTrip.tsx'].join(sep),
      mechanism[0],
    ])
    expect(filesMatching(/<PendingActionTrip\b/)).toEqual([
      ['components', 'layout', 'providers.tsx'].join(sep),
    ])
  })

  it('covers every control that uses the hook, and shows each one its outcome', () => {
    const callers = filesMatching(/\buseAuthGatedAction\(/).filter(
      rel => !OWNERS.has(rel)
    )
    expect(callers).toEqual([...CONTROLS_WITH_NOTE, ...CONTROLS_THAT_OPEN].sort())

    const withoutNote = callers.filter(
      rel =>
        !SOURCES.some(
          s =>
            s.rel === rel &&
            /<GatedActionNote\b/.test(s.code) &&
            /\bnote\b[^=]*\}\s*=\s*useAuthGatedAction\(/.test(s.code)
        )
    )
    expect(withoutNote).toEqual(CONTROLS_THAT_OPEN)

    const replayTest = readFileSync(
      join(ROOT, 'components', 'shared', 'gatedActionReplay.test.tsx'),
      'utf8'
    )
    const uncovered = callers.filter(
      rel => !replayTest.includes(`<${rel.split(sep).at(-1)!.replace('.tsx', '')}`)
    )
    expect(uncovered).toEqual([])
  })
})
