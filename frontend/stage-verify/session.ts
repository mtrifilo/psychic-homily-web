import { mkdirSync, renameSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { chromium, type Browser, type BrowserContext, type BrowserContextOptions } from '@playwright/test'
import {
  CONSENT_VERSION,
  STORAGE_KEY as CONSENT_STORAGE_KEY,
  createExpirationDate,
  type CookieConsentState,
} from '../lib/context/CookieConsentContext'
import { exchangeBypassCookie, FIREWALL_CHALLENGE, FirewallChallenge, isFirewallChallenge, type ExchangeFetch } from './bypass'
import { installAddressMask } from './mask'
import type { Redactor } from './redact'
import { Refusal } from './refusal'
import { GOTO_SETTLE_MS, Pacer, runSequence, takeScreenshot, withDeadline, type SequenceState, type StepResult } from './runner'
import { waitForSession } from './sessionSignal'
import { localSignInLink, ROLE_ACCOUNTS, stageSignInLink, type Minter, type SignedInRole } from './signin'
import type { Role, Step } from './steps'
import { isProductionHost, PRODUCTION_DOMAIN, STAGE_HOSTS, type Target } from './targets'
import { hasStrayPlace, pinLocation, TEST_LOCATION_OPTIONS } from './testLocation'

export type Theme = 'light' | 'dark'
export type ViewportWidth = 1440 | 390

const VIEWPORTS: Record<ViewportWidth, BrowserContextOptions> = {
  1440: { viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1 },
  390: { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true },
}

// /atlas draws with WebGL, which headless Chromium often lacks.
const WEBGL_ARGS = ['--use-gl=angle', '--enable-webgl', '--ignore-gpu-blocklist']

/**
 * Production's hosts do not resolve inside the driver's browser. This is the
 * layer that also covers what a route cannot see: redirect hops (a route is
 * called for the first URL only), WebSockets and workers. Exclusions come
 * first so the stage hosts keep resolving.
 */
export const PRODUCTION_RESOLVER_RULES = `--host-resolver-rules=${[
  ...[...STAGE_HOSTS].map(h => `EXCLUDE ${h}`),
  `MAP ${PRODUCTION_DOMAIN} ~NOTFOUND`,
  `MAP *.${PRODUCTION_DOMAIN} ~NOTFOUND`,
].join(', ')}`

/** One browser context's worth of work: a role, a page state and its steps. */
export interface RunSpec {
  role: Role
  phase: string
  theme: Theme
  width: ViewportWidth
  steps: Step[]
}

interface Landmark {
  role: string
  name: string
  visible: boolean
  text: string
}

/** A property of the run itself, checked after the steps, whatever they were. */
export interface Invariant {
  name: string
  pass: boolean
  detail?: string
}

export interface RunFacts {
  role: Role
  phase: string
  theme: Theme
  viewport: ViewportWidth
  pass: boolean
  documents: { url: string; status: number }[]
  finalUrl: string | null
  title: string | null
  landmarks: Landmark[]
  consoleErrors: string[]
  /** Production hosts any request named, redirect hops included (all blocked). */
  blockedProductionRequests: string[]
  /** Requests answered 429, by host and path. A note, not a failure. */
  rateLimited: { url: string; count: number }[]
  /** A document of this run was challenged by the Vercel firewall. */
  firewallChallenged: boolean
  /**
   * Whether the driver's pre-rejected consent record was still stored at the
   * end. False means the app discarded it (a consent version the checkout
   * does not know), so the banner may be in the screenshots.
   */
  consentBannerSuppressed: boolean | null
  steps: StepResult[]
  invariants: Invariant[]
  screenshots: string[]
  addressesMasked: number
  /** The page placed the visitor somewhere other than the test location; such evidence is never published. */
  strayPlace: boolean
  video: string | null
  error: string | null
}

export interface SessionOptions {
  target: Target
  outDir: string
  redactor: Redactor
  bypassSecret: string | undefined
  minter: Minter
  headed: boolean
  video: boolean
  stepTimeoutMs: number
  deadlineMs: number
  /** Minimum gap between page loads, across the whole command. */
  paceMs: number
  /** Called with every run recorded so far, after each run. */
  onProgress?: (runs: RunFacts[]) => void
}

type StorageState = Awaited<ReturnType<BrowserContext['storageState']>>

const MAX_CONSOLE_ERRORS = 50
const CLOSE_TIMEOUT_MS = 15_000
const ACTION_SLACK_MS = 2_000
const LANDMARK_TEXT_MAX = 1_500

/**
 * The consent record a visitor who chose "Reject All" would have. Seeding it
 * keeps the banner out of the evidence and analytics off for driver traffic;
 * the banner itself therefore cannot be checked with this driver.
 */
function rejectedConsent(): string {
  const consent: CookieConsentState = {
    version: CONSENT_VERSION,
    timestamp: new Date().toISOString(),
    expiresAt: createExpirationDate(),
    gpcDetected: false,
    categories: { essential: true, analytics: false },
    consentMethod: 'banner_reject_all',
  }
  return JSON.stringify(consent)
}

/**
 * Aborts every routed request to a production host and records every request
 * that named one, including redirect hops the route never sees (those fail to
 * resolve, PRODUCTION_RESOLVER_RULES). A main-frame request there fails the run.
 */
async function blockProduction(context: BrowserContext, onProduction: (host: string, mainFrame: boolean) => void): Promise<void> {
  context.on('request', request => {
    const host = new URL(request.url()).hostname
    if (isProductionHost(host)) onProduction(host, request.isNavigationRequest() && request.frame().parentFrame() === null)
  })
  await context.route(
    url => isProductionHost(url.hostname),
    route => route.abort('blockedbyclient')
  )
}

/**
 * The only way the driver creates a context: at the test location, before any
 * page can load. The sign-in context needs it too, because what the app saves
 * there is carried into the evidence runs.
 */
async function openContext(browser: Browser, options: BrowserContextOptions): Promise<BrowserContext> {
  const context = await browser.newContext({ ...options, ...TEST_LOCATION_OPTIONS, serviceWorkers: 'block' })
  try {
    await pinLocation(context)
  } catch (err) {
    await closeQuietly(context)
    throw err
  }
  return context
}

async function closeQuietly(context: BrowserContext): Promise<void> {
  await withDeadline(context.close(), CLOSE_TIMEOUT_MS, 'closing a browser context').catch(() => {})
}

/**
 * A fresh context that has exchanged the bypass (stage) and, for user and
 * admin, signed in. Returns its storage state in memory; it is never written
 * to disk because it holds the session cookie. No evidence is captured here,
 * so nothing from the sign-in page reaches a screenshot, video or facts file.
 */
async function bootstrap(browser: Browser, role: Role, opts: SessionOptions, signal: AbortSignal): Promise<StorageState> {
  const { target, redactor } = opts
  const context = await openContext(browser, {})
  let challenged = false
  context.on('response', response => {
    if (response.request().isNavigationRequest() && isFirewallChallenge(response.status(), response.headers())) challenged = true
  })
  try {
    await blockProduction(context, () => {})
    await exchangeBypassCookie(fetch as unknown as ExchangeFetch, context, target, opts.bypassSecret)
    if (role !== 'visitor') {
      await signIn(context, role, opts, signal)
    }
    if (challenged) throw new FirewallChallenge(`preparing the ${role} session`)
    return await context.storageState()
  } catch (err) {
    // A challenge explains whatever else failed, so it wins.
    if (challenged || err instanceof FirewallChallenge) throw new FirewallChallenge(`preparing the ${role} session`)
    if (err instanceof Refusal) throw err
    throw new Refusal(`could not prepare the ${role} session: ${redactor.clip((err as Error).message.split('\n')[0], 300)}`)
  } finally {
    await closeQuietly(context)
  }
}

/** What the profile read returns: its status and the two flags a role fixes. */
export interface ProfileFlags {
  status: number
  admin: boolean | null
  emailVerified: boolean | null
}

/** Why the profile read does not prove role, or null when it does. */
export function roleProblem(role: SignedInRole, profile: ProfileFlags): string | null {
  if (profile.status !== 200 || profile.admin === null || profile.emailVerified === null) {
    return `signed in as ${role}, but the profile read answered ${profile.status} without its admin and email_verified flags`
  }
  const want = ROLE_ACCOUNTS[role]
  if (profile.admin !== want.admin) return `the ${role} account has is_admin=${profile.admin}; refusing to run as the wrong role`
  if (profile.emailVerified !== want.emailVerified) {
    // A command can put back only the unverified role. A verified creatable
    // role is verified through the product's email, and only when create
    // registered it in front of the operator (stage accepts public sign-ups);
    // a hand-made account in the wrong state is the owner's to fix.
    const restore = !want.emailVerified
      ? `; restore it from backend/ with \`go run ./cmd/stage-sign-in-link create --role ${role} --confirm\``
      : want.creatable
        ? '; verify it only if create registered it in front of you, or the owner says to, by following the verification email stage sent to its tag; otherwise tell the owner (psy-stage-verify skill, The test accounts)'
        : '; tell the owner'
    return `the ${role} account has email_verified=${profile.emailVerified}, but the role requires email_verified=${want.emailVerified}; refusing to run${restore}`
  }
  return null
}

async function signIn(context: BrowserContext, role: SignedInRole, opts: SessionOptions, signal: AbortSignal): Promise<void> {
  const { target, redactor } = opts
  if (!target.signInAvailable) {
    throw new Refusal(`${role} cannot sign in on this ${target.name} target; a local stack must be isolated`)
  }
  const link =
    target.name === 'stage'
      ? await stageSignInLink(role, opts.minter, redactor, signal)
      : await localSignInLink(role, target, redactor)
  const page = await context.newPage()
  try {
    try {
      // The page's URL holds the token until the app moves on; nothing here
      // reads or reports it.
      await page.goto(link, { waitUntil: 'domcontentloaded', timeout: 45_000 })
      await page.waitForURL(url => !url.pathname.startsWith('/auth'), { timeout: 45_000 })
    } catch {
      throw new Refusal(`signing in as ${role} did not complete; the link may have expired or the account may be unusable`)
    }
    const unsettled = await waitForSession(page, role)
    if (unsettled) throw new Refusal(`signed in as ${role}, but ${unsettled}`)
    // The profile is read the way the app reads it, from the page, and only
    // its status and two flags leave the page: the body carries the address.
    const profile = await withDeadline(
      page.evaluate(async api => {
        const response = await fetch(`${api}/auth/profile`, { credentials: 'include' })
        let admin: unknown
        let emailVerified: unknown
        try {
          const body = await response.json()
          admin = body?.user?.is_admin ?? body?.is_admin
          emailVerified = body?.user?.email_verified ?? body?.email_verified
        } catch {}
        return {
          status: response.status,
          admin: typeof admin === 'boolean' ? admin : null,
          emailVerified: typeof emailVerified === 'boolean' ? emailVerified : null,
        }
      }, target.apiBase),
      20_000,
      'reading the profile'
    )
    const problem = roleProblem(role, profile)
    if (problem) throw new Refusal(problem)
  } finally {
    await page.close().catch(() => {})
  }
}

async function landmarks(state: SequenceState): Promise<Landmark[]> {
  const found = await state.page.evaluate(() => {
    const implicit: Record<string, string> = {
      main: 'main',
      header: 'banner',
      nav: 'navigation',
      footer: 'contentinfo',
      aside: 'complementary',
      section: 'region',
      search: 'search',
    }
    const selector =
      'main,[role=main],header,[role=banner],nav,[role=navigation],footer,[role=contentinfo],aside,[role=complementary],section[aria-label],section[aria-labelledby],[role=region],[role=search],search'
    return Array.from(document.querySelectorAll<HTMLElement>(selector)).flatMap(el => {
      const tag = el.tagName.toLowerCase()
      const explicit = el.getAttribute('role')
      // A header or footer inside sectioning content is not a landmark.
      if (!explicit && (tag === 'header' || tag === 'footer') && el.parentElement?.closest('article,aside,main,nav,section')) return []
      const labelledby = el.getAttribute('aria-labelledby')
      const name =
        el.getAttribute('aria-label') ||
        (labelledby ? labelledby.split(/\s+/).map(id => document.getElementById(id)?.textContent ?? '').join(' ').trim() : '')
      return [
        {
          role: explicit || implicit[tag] || tag,
          name,
          visible: el.getClientRects().length > 0,
          // Whole text: it is cut only after redaction.
          text: el.innerText || '',
        },
      ]
    })
  })
  // Read whole: a cut line no longer matches.
  if (found.some(l => hasStrayPlace(l.text))) state.onStrayPlace()
  return found.map(l => ({ ...l, name: state.redactor.clip(l.name, 200), text: state.redactor.clip(l.text, LANDMARK_TEXT_MAX) }))
}

/**
 * A failed payload for a client-side navigation the page actually made: an
 * error there renders an error page without a document load. Link prefetches
 * (which the steps never followed) and 429s (a rate limit, recorded as a note)
 * do not count.
 */
export function isClientNavigationError(headers: Record<string, string>, status: number): boolean {
  return headers['rsc'] === '1' && headers['next-router-prefetch'] === undefined && status >= 400 && status !== 429
}

/** What runOne observed, for the invariants every run gets. */
export interface Observations {
  role: Role
  firewallChallenged: boolean
  /** undefined: no page loaded; null: the session signal appeared; else why not. */
  unsettled: string | null | undefined
  lastDocumentStatus: number | undefined
  /** The status a goto step named for the last document; undefined when it named none. */
  expectedDocumentStatus: number | undefined
  clientNavigationErrors: number
  bypassHeaderRequests: number
  productionNavigation: boolean
  strayPlace: boolean
  /** null when the end screenshot was taken, else why not. */
  endShotProblem: string | null
}

export function buildInvariants(o: Observations): Invariant[] {
  const status = o.lastDocumentStatus
  const expected = o.expectedDocumentStatus
  return [
    { name: `not ${FIREWALL_CHALLENGE}`, pass: !o.firewallChallenged },
    {
      name: `the page settled as ${o.role}`,
      pass: o.unsettled === null,
      detail: o.unsettled === undefined ? 'no page was loaded' : (o.unsettled ?? undefined),
    },
    {
      name: `the last full page load answered ${expected ?? '2xx'}`,
      pass: expected !== undefined ? status === expected : status !== undefined && status >= 200 && status < 300,
      detail: status === undefined ? 'no document was loaded' : `status ${status}`,
    },
    {
      name: 'no client-side navigation answered an error',
      pass: o.clientNavigationErrors === 0,
      detail: `${o.clientNavigationErrors} error response(s) to client-side navigation requests`,
    },
    { name: 'no page request carried the bypass header', pass: o.bypassHeaderRequests === 0, detail: `${o.bypassHeaderRequests} request(s)` },
    { name: 'the page never navigated to production', pass: !o.productionNavigation },
    { name: 'the page placed the visitor nowhere but the test location', pass: !o.strayPlace },
    { name: 'the end screenshot was taken', pass: o.endShotProblem === null, detail: o.endShotProblem ?? undefined },
  ]
}

async function runOne(
  browser: Browser,
  spec: RunSpec,
  storage: StorageState,
  opts: SessionOptions,
  pacer: Pacer,
  signal: AbortSignal
): Promise<RunFacts> {
  const { redactor, target } = opts
  const prefix = `${spec.role}-${spec.phase}-${spec.theme}-${spec.width}`
  const videoDir = join(opts.outDir, '.video-' + prefix)
  const facts = emptyFacts(spec, null)
  const viewport = VIEWPORTS[spec.width]
  const context = await openContext(browser, {
    ...viewport,
    storageState: storage,
    colorScheme: spec.theme,
    recordVideo: opts.video ? { dir: videoDir, size: viewport.viewport! } : undefined,
  })
  let productionNavigation = false
  let bypassHeaderRequests = 0
  let clientNavigationErrors = 0
  const blocked = new Set<string>()
  const rateLimited = new Map<string, number>()
  let unsettled: string | null | undefined
  // Which document a goto step named a status for, by its place in
  // facts.documents: a later load by a click or Back is held to 2xx again.
  let expectedDocument: { count: number; status: number } | undefined
  try {
    await context.addInitScript(installAddressMask)
    await context.addInitScript(
      ({ key, value }) => {
        try {
          if (!localStorage.getItem(key)) localStorage.setItem(key, value)
        } catch {}
      },
      { key: CONSENT_STORAGE_KEY, value: rejectedConsent() }
    )
    await blockProduction(context, (host, mainFrame) => {
      blocked.add(host)
      if (mainFrame) productionNavigation = true
    })
    context.on('request', request => {
      if (request.headers()['x-vercel-protection-bypass'] !== undefined) bypassHeaderRequests++
    })
    const page = await context.newPage()
    page.on('console', msg => {
      if (msg.type() === 'error' && facts.consoleErrors.length < MAX_CONSOLE_ERRORS) {
        facts.consoleErrors.push(redactor.clip(msg.text(), 500))
      }
    })
    const pageErrors: string[] = []
    page.on('pageerror', err => {
      const message = redactor.clip(err.message, 500)
      pageErrors.push(message)
      if (facts.consoleErrors.length < MAX_CONSOLE_ERRORS) facts.consoleErrors.push(`uncaught: ${message}`)
    })
    page.on('response', response => {
      const request = response.request()
      const status = response.status()
      if (request.isNavigationRequest() && response.frame() === page.mainFrame()) {
        facts.documents.push({ url: redactor.text(response.url()), status })
        if (isFirewallChallenge(status, response.headers())) facts.firewallChallenged = true
      } else if (isClientNavigationError(request.headers(), status)) {
        clientNavigationErrors++
      }
      if (status === 429) {
        const url = new URL(response.url())
        const key = redactor.text(url.host + url.pathname)
        rateLimited.set(key, (rateLimited.get(key) ?? 0) + 1)
      }
    })

    const state: SequenceState = {
      page,
      target,
      redactor,
      outDir: opts.outDir,
      prefix,
      screenshots: facts.screenshots,
      addressesMasked: 0,
      onStrayPlace: () => {
        facts.strayPlace = true
      },
      results: facts.steps,
      saved: new Map(),
      defaultTimeoutMs: opts.stepTimeoutMs,
      actionSlackMs: ACTION_SLACK_MS,
      gotoSettleMs: GOTO_SETTLE_MS,
      pace: () => pacer.wait(),
      afterFirstLoad: async () => {
        unsettled = await waitForSession(page, spec.role, undefined, () => signal.aborted)
      },
      pageErrors,
      onExpectedStatus: status => {
        expectedDocument = { count: facts.documents.length, status }
      },
      aborted: () => signal.aborted,
    }
    const stepsPassed = await runSequence(state, spec.steps)
    // The page as the steps left it, as evidence whatever the outcome.
    const endShotProblem = await withDeadline(takeScreenshot(state, 'end', 10_000), 12_000, 'the end screenshot').then(
      () => null,
      (err: Error) => redactor.clip(err.message, 300)
    )
    facts.addressesMasked = state.addressesMasked
    facts.finalUrl = redactor.text(page.url())
    facts.title = redactor.text(await withDeadline(page.title(), 5_000, 'reading the title').catch(() => ''))
    facts.landmarks = await withDeadline(landmarks(state), 10_000, 'reading landmarks').catch(() => [])
    facts.consentBannerSuppressed = await withDeadline(
      page.evaluate(key => localStorage.getItem(key) !== null, CONSENT_STORAGE_KEY),
      5_000,
      'reading consent'
    ).catch(() => null)

    facts.invariants = buildInvariants({
      role: spec.role,
      firewallChallenged: facts.firewallChallenged,
      unsettled,
      lastDocumentStatus: facts.documents.at(-1)?.status,
      expectedDocumentStatus: expectedDocument?.count === facts.documents.length ? expectedDocument.status : undefined,
      clientNavigationErrors,
      bypassHeaderRequests,
      productionNavigation,
      strayPlace: facts.strayPlace,
      endShotProblem,
    })
    facts.pass = stepsPassed && facts.invariants.every(i => i.pass)
    if (facts.firewallChallenged) facts.error = new FirewallChallenge(`loading a ${spec.phase} page`).message
    facts.blockedProductionRequests = [...blocked].sort()
    facts.rateLimited = [...rateLimited].map(([url, count]) => ({ url, count }))
    const video = page.video()
    await closeQuietly(context)
    // A video cannot be checked frame by frame, so a stray run keeps none.
    if (video && !facts.strayPlace) {
      const file = `${prefix}.webm`
      renameSync(await video.path(), join(opts.outDir, file))
      facts.video = file
    }
  } catch (err) {
    facts.pass = false
    facts.error = redactor.clip((err as Error).message.split('\n')[0], 300)
    await closeQuietly(context)
  } finally {
    rmSync(videoDir, { recursive: true, force: true })
  }
  return facts
}

interface SessionResult {
  runs: RunFacts[]
  /** A role's session could not be prepared (no secret, no sign-in, wrong role). */
  refused: boolean
  /** A document was challenged by the Vercel firewall; the command stopped there. */
  challenged: boolean
}

/**
 * Runs every spec in its own browser context, so nothing carries from one run
 * to the next except the signed-in storage state of its role. One sign-in per
 * role per invocation. When the deadline passes, an abort signal stops the
 * steps and the sign-in command in flight and the browser is closed; the
 * remaining runs are reported as not run. After a firewall challenge nothing
 * more is loaded: no retry can help.
 */
export async function runAll(specs: RunSpec[], opts: SessionOptions): Promise<SessionResult> {
  mkdirSync(opts.outDir, { recursive: true, mode: 0o700 })
  const args = [PRODUCTION_RESOLVER_RULES, ...(opts.headed ? WEBGL_ARGS : [])]
  const browser = await chromium.launch({ headless: !opts.headed, args })
  const deadline = new AbortController()
  const deadlineReason = `the run deadline of ${opts.deadlineMs} ms passed`
  const timer = setTimeout(() => {
    deadline.abort()
    browser.close().catch(() => {})
  }, opts.deadlineMs)
  const states = new Map<Role, StorageState | Refusal>()
  const runs: RunFacts[] = []
  const pacer = new Pacer(opts.paceMs)
  let refused = false
  let challenged: string | null = null
  const record = (facts: RunFacts) => {
    runs.push(facts)
    opts.onProgress?.(runs)
  }
  try {
    for (const spec of specs) {
      const expired = deadline.signal.aborted
      if (expired || challenged) {
        record(emptyFacts(spec, expired ? deadlineReason : `not run: ${challenged}`))
        continue
      }
      if (!states.has(spec.role)) {
        try {
          states.set(spec.role, await bootstrap(browser, spec.role, opts, deadline.signal))
        } catch (err) {
          if (err instanceof FirewallChallenge) {
            challenged = err.message
            record({ ...emptyFacts(spec, err.message), firewallChallenged: true })
            continue
          }
          const refusal = err instanceof Refusal ? err : new Refusal(opts.redactor.text((err as Error).message))
          states.set(spec.role, refusal)
          if (!deadline.signal.aborted) refused = true
        }
      }
      const storage = states.get(spec.role)!
      if (storage instanceof Refusal) {
        record(emptyFacts(spec, deadline.signal.aborted ? deadlineReason : storage.message))
        continue
      }
      const facts = await runOne(browser, spec, storage, opts, pacer, deadline.signal)
      if (deadline.signal.aborted) facts.error = facts.error ?? deadlineReason
      if (facts.firewallChallenged) challenged = facts.error
      record(facts)
    }
  } finally {
    clearTimeout(timer)
    await withDeadline(browser.close(), CLOSE_TIMEOUT_MS, 'closing the browser').catch(() => {})
  }
  return { runs, refused, challenged: challenged !== null }
}

/** Facts for a run before anything happened; `error` says why it never ran. */
export function emptyFacts(spec: RunSpec, error: string | null): RunFacts {
  return {
    role: spec.role,
    phase: spec.phase,
    theme: spec.theme,
    viewport: spec.width,
    pass: false,
    documents: [],
    finalUrl: null,
    title: null,
    landmarks: [],
    consoleErrors: [],
    blockedProductionRequests: [],
    rateLimited: [],
    firewallChallenged: false,
    consentBannerSuppressed: null,
    steps: [],
    invariants: [],
    screenshots: [],
    addressesMasked: 0,
    strayPlace: false,
    video: null,
    error,
  }
}
