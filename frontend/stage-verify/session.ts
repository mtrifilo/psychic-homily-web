import { mkdirSync, renameSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { chromium, type Browser, type BrowserContext, type BrowserContextOptions } from '@playwright/test'
import {
  CONSENT_VERSION,
  STORAGE_KEY as CONSENT_STORAGE_KEY,
  createExpirationDate,
  type CookieConsentState,
} from '../lib/context/CookieConsentContext'
import { exchangeBypassCookie, FIREWALL_CHALLENGE, FirewallChallenge, isFirewallChallenge, type HeaderFetch } from './bypass'
import { installAddressMask } from './mask'
import type { Redactor } from './redact'
import { Refusal } from './refusal'
import { Pacer, runSequence, takeScreenshot, withDeadline, type SequenceState, type StepResult } from './runner'
import { waitForSession } from './sessionSignal'
import { localSignInLink, stageSignInLink, type Minter, type SignedInRole } from './signin'
import type { Role, Step } from './steps'
import { isProductionHost, type Target } from './targets'

export type Theme = 'light' | 'dark'
export type ViewportWidth = 1440 | 390

const VIEWPORTS: Record<ViewportWidth, BrowserContextOptions> = {
  1440: { viewport: { width: 1440, height: 900 }, deviceScaleFactor: 1 },
  390: { viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true },
}

// /atlas draws with WebGL, which headless Chromium often lacks.
const WEBGL_ARGS = ['--use-gl=angle', '--enable-webgl', '--ignore-gpu-blocklist']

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
  blockedProductionRequests: string[]
  /** Requests answered 429, by host and path. A note, not a failure. */
  rateLimited: { url: string; count: number }[]
  /** A document of this run was challenged by the Vercel firewall. */
  firewallChallenged: boolean
  steps: StepResult[]
  invariants: Invariant[]
  screenshots: string[]
  addressesMasked: number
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
}

type StorageState = Awaited<ReturnType<BrowserContext['storageState']>>

const MAX_CONSOLE_ERRORS = 50
const CLOSE_TIMEOUT_MS = 15_000
const ACTION_SLACK_MS = 2_000
const LANDMARK_TEXT_MAX = 1_500

/** The consent record a visitor who chose "Reject All" would have. */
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
 * Aborts every request to a production host. The facts list the hosts, and a
 * main-frame navigation there fails the run.
 */
async function blockProduction(context: BrowserContext, onBlocked: (host: string, mainFrame: boolean) => void): Promise<void> {
  await context.route(
    url => isProductionHost(url.hostname),
    route => {
      const request = route.request()
      const mainFrame = request.isNavigationRequest() && request.frame().parentFrame() === null
      onBlocked(new URL(request.url()).hostname, mainFrame)
      return route.abort('blockedbyclient')
    }
  )
}

async function closeQuietly(context: BrowserContext): Promise<void> {
  await withDeadline(context.close(), CLOSE_TIMEOUT_MS, 'closing a browser context').catch(() => {})
}

/**
 * The exchange's HeaderFetch: a navigation to exactly `url`, with `headers`
 * added by a route that matches that URL and nothing else. Redirects are not
 * routed, so a redirect never carries the headers anywhere.
 */
function navigationWithHeaders(context: BrowserContext): HeaderFetch {
  return async (url, headers) => {
    const only = (u: URL) => u.href === url
    await context.route(only, route => route.continue({ headers: { ...route.request().headers(), ...headers } }))
    const page = await context.newPage()
    try {
      const response = await page.goto(url, { timeout: 20_000, waitUntil: 'domcontentloaded' })
      return response?.status() ?? 0
    } finally {
      await context.unroute(only)
      await page.close().catch(() => {})
    }
  }
}

/**
 * A fresh context that has exchanged the bypass (stage) and, for user and
 * admin, signed in. Returns its storage state in memory; it is never written
 * to disk because it holds the session cookie. No evidence is captured here,
 * so nothing from the sign-in page reaches a screenshot, video or facts file.
 */
async function bootstrap(browser: Browser, role: Role, opts: SessionOptions): Promise<StorageState> {
  const { target, redactor } = opts
  const context = await browser.newContext({ serviceWorkers: 'block' })
  let challenged = false
  context.on('response', response => {
    if (response.request().isNavigationRequest() && isFirewallChallenge(response.status(), response.headers())) challenged = true
  })
  try {
    await blockProduction(context, () => {})
    await exchangeBypassCookie(navigationWithHeaders(context), context, target, opts.bypassSecret)
    if (role !== 'visitor') {
      await signIn(context, role, opts)
    }
    if (challenged) throw new FirewallChallenge(`preparing the ${role} session`)
    return await context.storageState()
  } catch (err) {
    // A challenge explains whatever else failed, so it wins.
    if (challenged) throw new FirewallChallenge(`preparing the ${role} session`)
    if (err instanceof Refusal) throw err
    throw new Refusal(`could not prepare the ${role} session: ${redactor.text((err as Error).message.split('\n')[0])}`)
  } finally {
    await closeQuietly(context)
  }
}

async function signIn(context: BrowserContext, role: SignedInRole, opts: SessionOptions): Promise<void> {
  const { target, redactor } = opts
  if (!target.signInAvailable) {
    throw new Refusal(`${role} cannot sign in on this ${target.name} target; a local stack must be isolated`)
  }
  const link =
    target.name === 'stage' ? await stageSignInLink(role, opts.minter, redactor) : await localSignInLink(role, target, redactor)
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
    // its status and admin flag leave the page: the body carries the address.
    const profile = await withDeadline(
      page.evaluate(async api => {
        const response = await fetch(`${api}/auth/profile`, { credentials: 'include' })
        let admin: unknown
        try {
          const body = await response.json()
          admin = body?.user?.is_admin ?? body?.is_admin
        } catch {}
        return { status: response.status, admin: typeof admin === 'boolean' ? admin : null }
      }, target.apiBase),
      20_000,
      'reading the profile'
    )
    if (profile.status !== 200 || profile.admin === null) {
      throw new Refusal(`signed in as ${role}, but the profile read answered ${profile.status} without an admin flag`)
    }
    if (profile.admin !== (role === 'admin')) {
      throw new Refusal(`the ${role} account has is_admin=${profile.admin}; refusing to run as the wrong role`)
    }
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
  return found.map(l => ({ ...l, name: state.redactor.clip(l.name, 200), text: state.redactor.clip(l.text, LANDMARK_TEXT_MAX) }))
}

async function runOne(browser: Browser, spec: RunSpec, storage: StorageState, opts: SessionOptions, pacer: Pacer): Promise<RunFacts> {
  const { redactor, target } = opts
  const prefix = `${spec.role}-${spec.phase}-${spec.theme}-${spec.width}`
  const videoDir = join(opts.outDir, '.video-' + prefix)
  const facts = emptyFacts(spec, null)
  const viewport = VIEWPORTS[spec.width]
  const context = await browser.newContext({
    ...viewport,
    storageState: storage,
    colorScheme: spec.theme,
    serviceWorkers: 'block',
    recordVideo: opts.video ? { dir: videoDir, size: viewport.viewport! } : undefined,
  })
  let productionNavigation = false
  let bypassHeaderRequests = 0
  const blocked = new Set<string>()
  const rateLimited = new Map<string, number>()
  // undefined until the first page load; then null once the session signal
  // appeared, or the message naming the signal that never did.
  let unsettled: string | null | undefined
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
    page.on('pageerror', err => {
      if (facts.consoleErrors.length < MAX_CONSOLE_ERRORS) facts.consoleErrors.push(redactor.clip(`uncaught: ${err.message}`, 500))
    })
    page.on('response', response => {
      const request = response.request()
      if (request.isNavigationRequest() && response.frame() === page.mainFrame()) {
        facts.documents.push({ url: redactor.text(response.url()), status: response.status() })
        if (isFirewallChallenge(response.status(), response.headers())) facts.firewallChallenged = true
      }
      if (response.status() === 429) {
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
      results: facts.steps,
      saved: new Map(),
      defaultTimeoutMs: opts.stepTimeoutMs,
      actionSlackMs: ACTION_SLACK_MS,
      pace: () => pacer.wait(),
      afterFirstLoad: async () => {
        unsettled = await waitForSession(page, spec.role)
      },
    }
    const stepsPassed = await runSequence(state, spec.steps)
    // The page as the steps left it, as evidence whatever the outcome.
    const endShot = await withDeadline(takeScreenshot(state, 'end', 10_000), 12_000, 'the end screenshot').then(
      () => null,
      (err: Error) => redactor.clip(err.message, 300)
    )
    facts.addressesMasked = state.addressesMasked
    facts.finalUrl = redactor.text(page.url())
    facts.title = redactor.text(await withDeadline(page.title(), 5_000, 'reading the title').catch(() => ''))
    facts.landmarks = await withDeadline(landmarks(state), 10_000, 'reading landmarks').catch(() => [])

    const last = facts.documents.at(-1)
    facts.invariants = [
      { name: `not ${FIREWALL_CHALLENGE}`, pass: !facts.firewallChallenged },
      {
        name: `the page settled as ${spec.role}`,
        pass: unsettled === null,
        detail: unsettled === undefined ? 'no page was loaded' : (unsettled ?? undefined),
      },
      {
        name: 'the last document answered 2xx',
        pass: last !== undefined && last.status >= 200 && last.status < 300,
        detail: last ? `status ${last.status}` : 'no document was loaded',
      },
      { name: 'no page request carried the bypass header', pass: bypassHeaderRequests === 0, detail: `${bypassHeaderRequests} request(s)` },
      { name: 'the page never navigated to production', pass: !productionNavigation },
      { name: 'the end screenshot was taken', pass: endShot === null, detail: endShot ?? undefined },
    ]
    facts.pass = stepsPassed && facts.invariants.every(i => i.pass)
    if (facts.firewallChallenged) facts.error = new FirewallChallenge(`loading a ${spec.phase} page`).message
    facts.blockedProductionRequests = [...blocked].sort()
    facts.rateLimited = [...rateLimited].map(([url, count]) => ({ url, count }))
    const video = page.video()
    await closeQuietly(context)
    if (video) {
      const file = `${prefix}.webm`
      renameSync(await video.path(), join(opts.outDir, file))
      facts.video = file
    }
  } catch (err) {
    facts.pass = false
    facts.error = redactor.text((err as Error).message.split('\n')[0])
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
 * role per invocation. When the deadline passes the browser is closed, which
 * fails whatever is in flight, and the remaining runs are reported as not run.
 * After a firewall challenge nothing more is loaded: no retry can help.
 */
export async function runAll(specs: RunSpec[], opts: SessionOptions): Promise<SessionResult> {
  mkdirSync(opts.outDir, { recursive: true, mode: 0o700 })
  const browser = await chromium.launch({ headless: !opts.headed, args: opts.headed ? WEBGL_ARGS : [] })
  let expired = false
  const deadlineReason = `the run deadline of ${opts.deadlineMs} ms passed`
  const timer = setTimeout(() => {
    expired = true
    browser.close().catch(() => {})
  }, opts.deadlineMs)
  const states = new Map<Role, StorageState | Refusal>()
  const runs: RunFacts[] = []
  const pacer = new Pacer(opts.paceMs)
  let refused = false
  let challenged: string | null = null
  try {
    for (const spec of specs) {
      if (expired || challenged) {
        runs.push(emptyFacts(spec, expired ? deadlineReason : `not run: ${challenged}`))
        continue
      }
      if (!states.has(spec.role)) {
        try {
          states.set(spec.role, await bootstrap(browser, spec.role, opts))
        } catch (err) {
          if (err instanceof FirewallChallenge) {
            challenged = err.message
            runs.push({ ...emptyFacts(spec, err.message), firewallChallenged: true })
            continue
          }
          const refusal = err instanceof Refusal ? err : new Refusal(opts.redactor.text((err as Error).message))
          states.set(spec.role, refusal)
          if (!expired) refused = true
        }
      }
      const storage = states.get(spec.role)!
      if (storage instanceof Refusal) {
        runs.push(emptyFacts(spec, expired ? deadlineReason : storage.message))
        continue
      }
      const facts = await runOne(browser, spec, storage, opts, pacer)
      if (expired) facts.error = facts.error ?? deadlineReason
      if (facts.firewallChallenged) challenged = facts.error
      runs.push(facts)
    }
  } finally {
    clearTimeout(timer)
    await withDeadline(browser.close(), CLOSE_TIMEOUT_MS, 'closing the browser').catch(() => {})
  }
  return { runs, refused, challenged: challenged !== null }
}

/** Facts for a run before anything happened; `error` says why it never ran. */
function emptyFacts(spec: RunSpec, error: string | null): RunFacts {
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
    steps: [],
    invariants: [],
    screenshots: [],
    addressesMasked: 0,
    video: null,
    error,
  }
}
