'use client'

import { Suspense } from 'react'
import { usePathname, useSearchParams } from 'next/navigation'
import { ChromeLink } from '@/components/layout/nav/ChromeLink'
import { useCookieConsent } from '@/lib/context/CookieConsentContext'
import { cn } from '@/lib/utils'
import { isFooterHiddenBelowXl } from './footerVisibility'
import { PRIVACY_HREF, TERMS_HREF, navGroupLabelClassName } from './nav/navData'
import { NoSnippet } from '@/components/shared/NoSnippet'

/**
 * Footer (PSY-389) — the editorial site footer from the Navigation & Discovery
 * Redesign (Figma `491:29`). Rendered globally in `app/layout.tsx`, so it
 * applies to every page, not just home, except below `xl` on the
 * viewport-filling routes listed in `footerVisibility.ts`.
 *
 * Brand col + four link columns (Discover / Browse / Community / About) + a
 * bottom sign-off row. The legacy footer's legal affordances are preserved in
 * the About column (Privacy, Terms, Contact) plus the Cookie Preferences
 * trigger — cookie consent is a button (it opens the preferences dialog), never
 * a navigation link.
 *
 * Link destinations are real routes only; the Figma "About / FAQ / Vision"
 * labels reference pages that don't exist yet, so the About column ships the
 * meta/legal links we actually have (PSY-389 scope-adjacent note).
 */

interface FooterColumn {
  heading: string
  links: ReadonlyArray<{ href: string; label: string; external?: boolean }>
}

// Forked destination list — canonical entries live in nav/navData.ts; folding
// these columns into composition from them (with deliberate footer-copy
// overrides) is tracked follow-up work.
const FOOTER_COLUMNS: ReadonlyArray<FooterColumn> = [
  {
    heading: 'Discover',
    links: [
      { href: '/shows', label: 'Shows' },
      { href: '/artists', label: 'Artists' },
      { href: '/venues', label: 'Venues' },
      { href: '/releases', label: 'Releases' },
      { href: '/labels', label: 'Labels' },
      { href: '/festivals', label: 'Festivals' },
    ],
  },
  {
    heading: 'Browse',
    links: [
      { href: '/collections', label: 'Collections' },
      { href: '/charts', label: 'Charts' },
      { href: '/tags', label: 'Tags' },
      { href: '/scenes', label: 'Scenes' },
      { href: '/atlas', label: 'Atlas' },
      { href: '/radio', label: 'Radio' },
    ],
  },
  {
    heading: 'Community',
    links: [
      { href: '/contribute', label: 'Contribute' },
      { href: '/requests', label: 'Requests' },
      { href: '/community/leaderboard', label: 'Leaderboard' },
      { href: '/shows/submit', label: 'Submit a show' },
    ],
  },
]

/**
 * The clock may not be read while a page is prerendered: Next stops the render
 * there, and everything after the footer is lost with it. The search
 * parameters are unknown until a request, so reading them first suspends this
 * component before it reaches the clock. A prerendered footer therefore leaves
 * the year to the browser; one rendered for a request has it in the HTML.
 */
function CurrentYear() {
  useSearchParams()
  return new Date().getFullYear()
}

export default function Footer() {
  const { openPreferences } = useCookieConsent()
  const hiddenBelowXl = isFooterHiddenBelowXl(usePathname())

  return (
    <footer
      className={cn(
        'mt-auto w-full border-t border-border/60',
        hiddenBelowXl && 'hidden xl:block'
      )}
    >
      <div className="mx-auto max-w-7xl px-4 pb-10 pt-11 md:px-8">
        <div className="flex flex-col gap-10 md:flex-row md:items-start">
          {/* Brand column */}
          <div className="flex flex-col gap-2.5 md:w-80">
            <div className="flex items-center gap-2.5">
              <span
                className="size-5 shrink-0 rounded-full bg-primary"
                aria-hidden
              />
              <span className="text-sm font-semibold tracking-wide text-foreground">
                PSYCHIC HOMILY
              </span>
            </div>
            <p className="text-[13px] text-muted-foreground">
              <NoSnippet>Your music knowledge graph.</NoSnippet>
            </p>
          </div>

          {/* Link columns */}
          {FOOTER_COLUMNS.map(column => (
            <nav
              key={column.heading}
              aria-label={column.heading}
              className="flex flex-1 flex-col gap-2.5"
            >
              <p className={navGroupLabelClassName}>
                {column.heading}
              </p>
              {column.links.map(link => (
                <ChromeLink
                  key={link.href}
                  href={link.href}
                  className="text-[13px] font-medium text-muted-foreground transition-colors hover:text-foreground"
                >
                  {link.label}
                </ChromeLink>
              ))}
            </nav>
          ))}

          {/* About / meta column — real routes only (see header note). */}
          <nav aria-label="About" className="flex flex-1 flex-col gap-2.5">
            <p className={navGroupLabelClassName}>
              About
            </p>
            <ChromeLink
              href={PRIVACY_HREF}
              className="text-[13px] font-medium text-muted-foreground transition-colors hover:text-foreground"
            >
              Privacy Policy
            </ChromeLink>
            <ChromeLink
              href={TERMS_HREF}
              className="text-[13px] font-medium text-muted-foreground transition-colors hover:text-foreground"
            >
              Terms of Service
            </ChromeLink>
            <ChromeLink
              href="mailto:hello@psychichomily.com"
              className="text-[13px] font-medium text-muted-foreground transition-colors hover:text-foreground"
            >
              Contact
            </ChromeLink>
            <button
              type="button"
              onClick={openPreferences}
              className="text-left text-[13px] font-medium text-muted-foreground transition-colors hover:text-foreground"
            >
              Cookie Preferences
            </button>
            <a
              href="https://psychichomily.substack.com/"
              target="_blank"
              rel="noopener noreferrer"
              className="text-[13px] font-medium text-muted-foreground transition-colors hover:text-foreground"
            >
              Substack ↗
            </a>
          </nav>
        </div>

        <div className="mt-8 flex flex-col gap-2 text-xs text-muted-foreground sm:flex-row sm:items-center sm:justify-between">
          <p>
            &copy; <Suspense fallback={null}><CurrentYear /></Suspense> Psychic Homily
          </p>
        </div>
      </div>
    </footer>
  )
}
