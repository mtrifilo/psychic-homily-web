'use client'

import { useState } from 'react'
import dynamic from 'next/dynamic'
import Image from 'next/image'
import { usePathname } from 'next/navigation'
import { ChromeLink } from '@/components/layout/nav/ChromeLink'
import { CanvasSectionErrorBoundary } from '@/components/shared/CanvasSectionErrorBoundary'
import { Moon, Sun } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { useAuthContext } from '@/lib/context/AuthContext'
import { cn } from '@/lib/utils'
import { useThemeToggle } from './mode-toggle'
import { PrimaryNav } from './nav/PrimaryNav'
import { isDefaultTopBar } from './nav/navShortcuts'
import { useNavShortcuts } from './nav/useNavShortcuts'
import { SearchTrigger } from './nav/SearchTrigger'
import { UserMenu } from './nav/UserMenu'

// Static SVG filter for the logo glitch effect. Hoisted to module scope so the
// (animated, non-trivial) filter tree is created once rather than rebuilt on
// every TopBar re-render (theme toggle, route change, auth change).
const glitchFilter = (
  <svg width="0" height="0" className="absolute">
    <defs>
      <filter id="glitch">
        <feTurbulence type="fractalNoise" baseFrequency="0.003 0.002" numOctaves="1" seed="1" result="noise1">
          <animate attributeName="seed" dur="2s" values="1;2;3;4;5;6;7;8;1" repeatCount="indefinite" />
        </feTurbulence>
        <feDisplacementMap in="SourceGraphic" in2="noise1" scale="3" result="base" />
        <feTurbulence type="fractalNoise" baseFrequency="0.09" numOctaves="1" seed="1" result="noise2">
          <animate attributeName="seed" dur="0.3s" values="1;5;1" repeatCount="indefinite" calcMode="discrete" />
        </feTurbulence>
        <feDisplacementMap in="base" in2="noise2" scale="1" />
      </filter>
    </defs>
  </svg>
)

// The signed-in Home tab's mark (see TopBar's note). A separate chunk, so
// the scripts every route loads carry none of the wordmark, its rig or the
// account preferences it reads: the chunk is fetched only where the mark
// renders, and the server render of such a page preloads it. Its own
// Suspense boundary (the `loading` fallback, which draws nothing) keeps a
// pending fetch from suspending anything around the bar. A failed fetch
// throws to the error boundary around it, and the bar shows the eye instead.
const HomeBarMark = dynamic(
  () => import('@/features/home/components/HomeBarMark').then(module => module.HomeBarMark),
  { loading: () => null }
)

// The global top bar (PSY-1013) — the primary navigation chrome that replaces
// the retired left sidebar. It is a thin shell that composes:
//   • brand (clickable logo, left-aligned) + explicit labelled PrimaryNav
//   • the dominant search field (→ CommandPalette); below `sm` it condenses to
//     an icon-only tap target (PSY-1020 — search stays reachable on phones)
//   • a bare sun/moon theme toggle + the account cluster / login link
// It is public chrome only: the mobile admin drawer that used to sit in the
// left cluster moved into app/admin/layout.tsx (PSY-1817), and the public
// hamburger sheet was retired by PSY-1020's bottom tab bar.
// The Browse / Contribute menus, the authenticated bar, and the palette re-skin
// are each elaborated by their own follow-up tickets (Radio became a plain
// /radio link in PSY-1057); this file just assembles the seams.
//
// The bar's markup is the same in both nav layouts. In side mode the global nav
// lives in the rail, and PrimaryNav hides itself by CSS (see PrimaryNav), which
// leaves a slim brand + search + theme + account bar.
//
// The signed-in Home tab's masthead: below `sm`, where the bar has no text
// wordmark, on `/` for a viewer settled as signed in, the dot-field wordmark
// (HomeBarMark, the rig) takes the eye's cell. From `sm` this bar is as shipped and HomeNameplate
// shows the wordmark instead; the two files' `sm` classes are one contract, so
// change them together. It reads the same
// settled auth signal as BottomTabBar, which AuthHydrator seeds before the
// shell renders, so the server HTML already carries the right brand and
// hydration does not swap it.
export function TopBar() {
  const { toggle: toggleTheme } = useThemeToggle()
  const pathname = usePathname()
  const { user, authStatus } = useAuthContext()
  // Latched for the life of the bar: next/dynamic caches a failed import, so
  // rendering the mark again would only throw again.
  const [barMarkFailed, setBarMarkFailed] = useState(false)
  const showsHomeWordmark =
    pathname === '/' && authStatus === 'authenticated' && user !== null && !barMarkFailed
  // Only a bar of a person's own links may lose one to a narrow row. See the
  // width note on the right group.
  const linksMayDrop = !isDefaultTopBar(useNavShortcuts().topBar)

  return (
    <>
      {glitchFilter}

      <header className="sticky top-0 z-50 flex h-[var(--topbar-height)] w-full items-center justify-between border-b border-border/50 bg-background/95 px-4 backdrop-blur-sm supports-[backdrop-filter]:bg-background/60 sm:px-6">
        {/* Left: brand + primary nav.
            `shrink-0`: the brand and the default nav links are the bar's
            fixed frame. Left to itself the group would absorb part of any
            width shortfall by wrapping the wordmark onto two lines (measured
            at 1280px), and the brand keeps its own `shrink-0` for that
            reason. With a person's own links the group may narrow from
            `xl`, and what narrows inside it is PrimaryNav's link list, after
            the search field: see the width note on the right group. */}
        <div
          className={cn(
            'flex shrink-0 items-center gap-3 xl:gap-[30px]',
            linksMayDrop && 'xl:min-w-0 xl:shrink'
          )}
        >
          <ChromeLink href="/" aria-label="Psychic Homily, home" className="flex shrink-0 items-center gap-2 transition-opacity hover:opacity-80">
            {/* Below a 390px viewport the mark narrows (the ink re-fits)
                rather than push the 36px search target past the bar's right
                padding: 100vw less the two 16px paddings, the search target
                and a 16px gap. Nothing else shares the row below `sm`. */}
            {showsHomeWordmark && (
              <CanvasSectionErrorBoundary sentryTag="home-bar-mark" onError={() => setBarMarkFailed(true)}>
                <HomeBarMark className="max-w-[calc(100vw-5.25rem)] sm:hidden" />
              </CanvasSectionErrorBoundary>
            )}
            <div
              className={cn(
                'relative size-[36px] overflow-hidden rounded-md',
                showsHomeWordmark && 'hidden sm:block'
              )}
            >
              {/* Raster, not vector, on purpose (PSY-1771): the predecessor
                  `/PsychicHomilyLogov2.svg` put 166 KB on the wire of every
                  route because `next/image` cannot optimize SVG. Same artwork
                  at 144x144, i.e. 4x the 36px display size, so it holds up
                  to a 4x DPR. Regenerate from the vector source in git
                  history.

                  `unoptimized` spends ~3 KB per fetch to buy cacheability;
                  next.config.ts has the measurement and pins the header. It
                  also means one file serves every client with no `Accept`
                  negotiation, which is why this is PNG and not the smaller
                  WebP. */}
              <Image
                src="/psychic-homily-logo-v1.png"
                alt=""
                width={36}
                height={36}
                priority
                unoptimized
                className="rounded-md"
                style={{ filter: 'url(#glitch)' }}
              />
            </div>
            <span className="hidden text-[15px] font-semibold uppercase tracking-[0.04em] text-foreground sm:inline">
              Psychic Homily
            </span>
          </ChromeLink>
          <PrimaryNav />
        </div>

        {/* Right: search + theme + account.
            PSY-1638. Every control in here is `shrink-0` (the Button base
            variant sets it), so the row used to be rigid: at exactly `xl` the
            8-item PrimaryNav appears AND the search jumps 220→320px in the same
            breakpoint, putting 1277px of content in a 1232px box at a 1280px
            viewport. `justify-between` lays out from the start when free space
            is negative, so the surplus fell off the right edge and took the
            avatar with it — its centre was not even hittable.

            The search field is the one element here with an arbitrary width, so
            it is the one that gives: the two `min-w-0`s below let the flex
            algorithm take the shortfall out of the only item that still has a
            shrink factor. It keeps its full 220/320px whenever the row fits
            and narrows (label truncates, ⌘K hint stays) when it does not.

            That is the whole rule for the default links, at every width: they
            never drop. They are the bar of every viewer who has not chosen
            links of their own, and a dropped link is the answer to a list a
            person filled with longer names, not to this one, so the field
            gives up all the width it has before anything else moves. Text
            enlarged without the window (a browser's text-only zoom) is what
            asks that of it at `xl` and up.

            Any other list (`linksMayDrop`) is a person's own choice of
            links and may hold long names, so from `xl`, where the links join the
            row, the order in which things give is fixed instead: the search
            field first, down to a 160px floor, and only then the links,
            which drop off the end one whole link at a time (see
            PrimaryNav). It is the flex algorithm that orders it, not a pair
            of shrink factors, which would narrow both at once and cost a link
            the moment the row was a pixel short. This group grows from
            nothing into whatever the left group leaves (`flex-1`), and its
            automatic minimum (`min-w-auto`) is its fixed controls plus the
            field's floor, so the left group is asked to narrow only when
            this one cannot. The field takes that width up to 320px. Its
            `w-0` is what makes the floor exact: a box with a set width
            contributes that width, not its label's, to this group's
            minimum. */}
        <div
          className={cn(
            'flex min-w-0 items-center gap-[14px]',
            linksMayDrop && 'xl:min-w-auto xl:flex-1 xl:justify-end'
          )}
        >
          {/* ONE search trigger at every width (PSY-1818): the box is 36px —
              an icon tap target — below `sm` and the full field above it, and
              SearchTrigger adapts its own chrome to fit. The `sm` here and the
              `sm` in SearchTrigger's class list are one contract; SearchTrigger
              documents what breaks if they diverge. `shrink-0` below `sm`
              because a 36px icon has nothing to give; at `sm`+ it goes back to
              being the row's designated slack absorber per the note above. */}
          <div
            role="search"
            className={cn(
              'w-9 min-w-0 shrink-0 sm:w-[220px] sm:shrink',
              linksMayDrop ? 'xl:w-0 xl:max-w-[320px] xl:min-w-[160px] xl:grow' : 'xl:w-[320px]'
            )}
          >
            <SearchTrigger />
          </div>

          <Button
            variant="ghost"
            size="icon"
            className="hidden sm:flex"
            onClick={toggleTheme}
          >
            <Sun className="size-[1.2rem] rotate-0 scale-100 transition-all dark:-rotate-90 dark:scale-0" />
            <Moon className="absolute size-[1.2rem] rotate-90 scale-0 transition-all dark:rotate-0 dark:scale-100" />
            <span className="sr-only">Toggle theme</span>
          </Button>

          <div className="hidden items-center sm:flex">
            <UserMenu />
          </div>
        </div>
      </header>
    </>
  )
}
