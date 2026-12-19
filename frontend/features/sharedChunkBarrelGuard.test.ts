import { describe, it, expect } from 'vitest'

/**
 * PSY-1772 regression gate.
 *
 * Turbopack does not tree-shake `'use client'` barrels per-export, so merely
 * LISTING a component in a barrel that is reachable from `app/layout.tsx` puts
 * that component in the one client chunk every route loads eagerly — nobody has
 * to import the name for it to cost bytes.
 *
 * The eviction those components got is therefore held in place by an ABSENCE,
 * and an absence is invisible: re-adding `export { ShowDetail } from
 * './ShowDetail'` typechecks, passes every other test, and silently undoes the
 * work. `next build` is not run in CI, so nothing else would notice.
 *
 * This file makes the absence assertable. If it fails, do not "fix" it by
 * loosening the assertion — either import the component from its file (the
 * route pages do this via `dynamic()`), or re-measure the shared chunk and
 * update the ticket.
 *
 * Which barrels the root layout reaches is asserted separately, by
 * app/atlas/atlasEagerSetGuard.test.ts. This file keeps the barrels lean so
 * that a barrel which becomes reachable again does not bring these back.
 *
 * Deliberately NOT asserted here: the sibling detail components in
 * features/{venues,labels,festivals,requests}. Those are barrel-exported today
 * and were measured to be outside the global chunk (their barrels are not
 * root-layout-reachable), so an assertion would be describing luck rather than
 * an invariant. See the PSY-1772 PR for the follow-up.
 */

const EVICTED: ReadonlyArray<readonly [string, () => Promise<object>, readonly string[]]> = [
  ['@/features/shows', () => import('@/features/shows'), ['ShowDetail']],
  // The home variants are deep-imported by app/_components/HomeContentSlot.tsx
  // (PSY-2103), which mounts BOTH; a barrel export would ship the signed-in
  // module's tree to every anonymous homepage load.
  [
    '@/features/home',
    () => import('@/features/home'),
    [
      'AnonymousHome',
      'SignedInHome',
      'SavedShowsModule',
      'NearbyShowsSection',
      // PSY-2104's customize-home surface. HomeSectionList is deep-imported by
      // the Settings "Home page" card, which the auth barrel lists; a
      // home-barrel export would put the whole signed-in home wherever that
      // barrel is reachable.
      'HomeLayoutRuntime',
      'HomePageEndRow',
      'HomeSectionList',
      // The venues map section, and the pane that holds its lazy map.
      'NearbyVenuesSection',
      'NearbyVenuesMapPane',
    ],
  ],
  ['@/features/shows/components', () => import('@/features/shows/components'), ['ShowDetail']],
  ['@/features/tags', () => import('@/features/tags'), ['TagDetail']],
  ['@/features/tags/components', () => import('@/features/tags/components'), ['TagDetail']],
  ['@/features/scenes', () => import('@/features/scenes'), ['SceneDetailView']],
  [
    '@/features/scenes/components',
    () => import('@/features/scenes/components'),
    // SceneCalendar joins the eviction list (PSY-1783). It is now a SERVER
    // component deep-imported by `app/scenes/[slug]/page.tsx` (PSY-1850), which
    // makes listing it here worse than it was: a `'use client'` barrel export
    // would drag a server-only module into the client chunk every route loads.
    //
    // SceneRooms / SceneNewBands / SceneRoster / SceneCollections /
    // SceneGapLine / SceneCrews join it for the same reason. They are named HERE and not only in the
    // barrel's own comment because a comment does not fail a build: without
    // these entries a future `export { SceneRoster }` typechecks, passes every
    // test, and ships the whole roster surface into the global chunk silently.
    [
      'SceneDetailView',
      'SceneGraph',
      'SceneCalendar',
      'SceneRooms',
      'SceneNewBands',
      'SceneRoster',
      'SceneCollections',
      'SceneGapLine',
      'SceneCrews',
      // Statically imports MapLibre; its callers load it through next/dynamic.
      'RoomsMapCanvas',
    ],
  ],
  [
    '@/features/releases/components',
    () => import('@/features/releases/components'),
    ['ReleaseDetail'],
  ],
  [
    // PSY-1905's merged Follow control. `components/shared` is imported widely,
    // and this chain is the worst case the guard exists for:
    // LibraryAlertsBar -> HomeMetroField -> @/features/charts/hooks/useCharts.
    // Barrel-exporting any of them would ship the charts hooks to every route
    // that reaches the barrel. Their own files carry a comment saying so, and a
    // comment does not fail a build.
    '@/components/shared',
    () => import('@/components/shared'),
    [
      'FollowAlertsReveal',
      'FollowAlertsMenu',
      'LibraryAlertsBar',
      'HomeMetroSelect',
      'AlertChipRadioGroup',
    ],
  ],
]

describe('shared-chunk barrel guard (PSY-1772)', () => {
  // These barrels pull a whole feature's client surface, so evaluating one can
  // exceed the 5s default. That cost is the very thing being guarded against.
  const BARREL_LOAD_TIMEOUT_MS = 30_000

  for (const [name, load, forbidden] of EVICTED) {
    it(
      `${name} does not re-export ${forbidden.join(' / ')}`,
      async () => {
        const barrel = await load()
        for (const forbiddenName of forbidden) {
          expect(Object.keys(barrel)).not.toContain(forbiddenName)
        }
      },
      BARREL_LOAD_TIMEOUT_MS,
    )
  }

  it('the evicted components are still importable from their own files', async () => {
    const [shows, tags, scenes, sceneGraph, releases] = await Promise.all([
      import('@/features/shows/components/ShowDetail'),
      import('@/features/tags/components/TagDetail'),
      import('@/features/scenes/components/SceneDetail'),
      import('@/features/scenes/components/SceneGraph'),
      import('@/features/releases/components/ReleaseDetail'),
    ])
    expect(typeof shows.ShowDetail).toBe('function')
    expect(typeof tags.TagDetail).toBe('function')
    expect(typeof scenes.SceneDetailView).toBe('function')
    expect(typeof sceneGraph.SceneGraph).toBe('function')
    expect(typeof releases.ReleaseDetail).toBe('function')
  })
})
