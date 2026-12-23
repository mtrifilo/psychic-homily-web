/**
 * Which browser specs to run for a changed path. Globs are over repository
 * paths. Every spec under e2e/ has an entry and every glob matches a tracked
 * file; tests-for-change.test.ts checks both. A spec that is itself changed always
 * runs, so no entry lists its own file.
 *
 * An entry names the pages a spec opens and the components those pages exist
 * to show. Code that nearly every page renders belongs in SHARED, not in an
 * entry: listing it here would select most of the suite for any change.
 */

const SHOWS = ['frontend/features/shows/{components,hooks}/**', 'frontend/features/shows/*.{ts,tsx}']
const SHOW_LIST = ['frontend/app/shows/page.tsx', ...SHOWS]
const SHOW_DETAIL = ['frontend/app/shows/[slug]/page.tsx', ...SHOWS]
const VENUE_DETAIL = ['frontend/app/venues/[slug]/**', 'frontend/features/venues/components/**']
const ARTIST_DETAIL = ['frontend/app/artists/**', 'frontend/features/artists/components/**']
const HOME = ['frontend/app/page.tsx', 'frontend/features/home/**']
const ATLAS = ['frontend/app/atlas/**', 'frontend/features/scenes/components/**', 'frontend/features/scenes/basemap/**', 'frontend/lib/atlasMapReady*']
const LIBRARY = ['frontend/app/library/**', 'frontend/features/library/**']
const SETTINGS = ['frontend/app/settings/**', 'frontend/features/settings/**']
const COLLECTIONS = ['frontend/app/collections/**', 'frontend/features/collections/**', 'backend/internal/api/handlers/community/collection*.go']
const AUTH = ['frontend/app/auth/**', 'frontend/features/auth/**', 'backend/internal/api/handlers/auth/**', 'backend/internal/services/auth/**']
const NAV = ['frontend/components/layout/**', 'frontend/lib/nav-mode.ts']
const CITY_FILTER = ['frontend/components/filters/**']
const SAVE = ['frontend/components/shared/{SaveButton,FirstSaveHint,batchedSaveData}*', 'backend/internal/api/handlers/engagement/saved_show*.go']
const CALENDAR = ['backend/internal/api/handlers/engagement/{calendar,saved_shows_calendar}*.go']

export const SPEC_MAP: Record<string, readonly string[]> = {
  'admin/admin-guard.spec.ts': ['frontend/app/admin/{layout,admin-guard,page}.tsx', 'frontend/features/auth/**'],
  'admin/pending-shows.spec.ts': ['frontend/app/admin/pending-shows/**', 'backend/internal/api/handlers/admin/admin_shows.go'],
  'admin/verify-venue.spec.ts': ['frontend/app/admin/unverified-venues/**', 'backend/internal/api/handlers/admin/admin_venues.go'],

  'auth/login.spec.ts': AUTH,
  'auth/magic-link.spec.ts': [...AUTH, 'frontend/lib/magic-link.ts'],
  'auth/oauth-google-new-identity.spec.ts': AUTH,
  'auth/oauth-google.spec.ts': AUTH,
  'auth/passkey.spec.ts': [...AUTH, ...SETTINGS],
  'auth/password-reset.spec.ts': [...AUTH, 'frontend/lib/password-reset.ts'],
  'auth/recover.spec.ts': AUTH,
  'auth/register.spec.ts': AUTH,
  'auth/verify-email.spec.ts': [...AUTH, 'frontend/app/verify-email/**'],

  'pages/add-to-collection.spec.ts': [...COLLECTIONS, 'frontend/components/shared/AddToCollectionButton.tsx'],
  'pages/app-icons.spec.ts': ['frontend/app/{manifest.ts,layout.tsx,apple-icon.png}', 'frontend/next.config.ts', 'frontend/public/**/*icon*'],
  'pages/artist-detail.spec.ts': ARTIST_DETAIL,
  'pages/atlas-credit.spec.ts': ATLAS,
  'pages/atlas-sheets.spec.ts': ATLAS,
  'pages/atlas.spec.ts': ATLAS,
  'pages/city-filter-mobile.spec.ts': [...CITY_FILTER, 'frontend/features/home/components/NearbyCityControl.tsx'],
  'pages/city-filter.spec.ts': [...CITY_FILTER, ...SHOW_LIST],
  'pages/collection.spec.ts': LIBRARY,
  'pages/command-palette-groups.spec.ts': ['frontend/components/layout/CommandPalette.tsx', 'frontend/components/ui/command.tsx'],
  'pages/command-palette-radio.spec.ts': [
    'frontend/components/layout/CommandPalette.tsx',
    'frontend/components/ui/command.tsx',
    'backend/internal/api/handlers/catalog/radio_search.go',
  ],
  'pages/command-popover-keyboard.spec.ts': [
    'frontend/components/ui/command.tsx',
    'frontend/features/scenes/components/AtlasSearch.tsx',
    ...CITY_FILTER,
  ],
  'pages/comments.spec.ts': ['frontend/features/comments/**', 'backend/internal/api/handlers/engagement/comment*.go'],
  'pages/content-detail.spec.ts': [
    'frontend/app/{releases,labels,festivals}/**',
    'frontend/features/{releases,labels,festivals}/components/**',
    'frontend/lib/seo/**',
  ],
  'pages/cursor.spec.ts': ['frontend/app/globals.css', 'frontend/components/ui/**', 'frontend/components/shared/BracketLink.tsx'],
  'pages/follow-and-save.spec.ts': [
    ...LIBRARY,
    ...SAVE,
    'frontend/components/shared/Follow*',
    'backend/internal/api/handlers/engagement/follow*.go',
  ],
  'pages/former-slugs.spec.ts': [
    'frontend/proxy.ts',
    'frontend/app/{artists,venues}/[slug]/**',
    'backend/internal/api/handlers/catalog/{artist,venue}.go',
    'backend/internal/api/handlers/admin/admin_venues.go',
  ],
  'pages/graph.spec.ts': ['frontend/app/graph/**', 'frontend/features/graph/**', 'frontend/components/graph/**'],
  'pages/home-bar-mark.spec.ts': [...HOME, 'frontend/components/layout/TopBar.tsx'],
  'pages/home-nameplate-rig.spec.ts': HOME,
  'pages/home.spec.ts': [...HOME, ...SAVE, 'frontend/components/layout/Footer.tsx', 'backend/internal/api/handlers/explore/**'],
  'pages/library-calendar.spec.ts': [...LIBRARY, ...CALENDAR],
  'pages/my-submissions.spec.ts': ['frontend/app/contribute/**', 'frontend/features/contributions/**', 'frontend/components/shared/SubmissionSuccessDialog.tsx'],
  'pages/nav-layout.spec.ts': [...NAV, 'frontend/app/settings/appearance/**'],
  'pages/nav-shortcuts-bars.spec.ts': NAV,
  'pages/nav-shortcuts-editor.spec.ts': [...NAV, ...SETTINGS],
  'pages/navigation.spec.ts': [
    'frontend/app/{artists,venues,releases,labels,festivals}/**',
    'frontend/components/shared/{Breadcrumb,EntityDetailLayout}.tsx',
  ],
  'pages/not-found.spec.ts': [
    'frontend/proxy.ts',
    'frontend/app/**/not-found.tsx',
    'frontend/app/{artists,collections,festivals,labels,releases,scenes,shows,tags,venues}/**',
  ],
  'pages/private-collection-owner.spec.ts': COLLECTIONS,
  'pages/profile.spec.ts': ['frontend/app/profile/**', 'frontend/features/profile/**', ...SETTINGS],
  'pages/protected-routes.spec.ts': [
    'frontend/proxy.ts',
    'frontend/app/{library,submissions,settings}/**',
    'frontend/app/contribute/submissions/**',
    'frontend/features/auth/**',
  ],
  'pages/radio.spec.ts': ['frontend/app/radio/**', 'frontend/features/radio/**', 'backend/internal/api/handlers/catalog/radio*.go'],
  'pages/save-show.spec.ts': [...SAVE, ...SHOW_DETAIL],
  'pages/saved-shows-calendar-panel.spec.ts': [...SAVE, ...CALENDAR, 'frontend/app/library/calendar/**'],
  'pages/settings-calendar-card.spec.ts': [...SETTINGS, ...CALENDAR],
  'pages/settings-hub.spec.ts': SETTINGS,
  'pages/show-detail.spec.ts': [...SHOW_DETAIL, 'backend/internal/api/handlers/catalog/show*.go'],
  'pages/show-list-actions.spec.ts': [...SHOW_LIST, ...SAVE],
  'pages/shows.spec.ts': [
    ...SHOW_LIST,
    'frontend/app/shows/[slug]/[month]/**',
    'frontend/components/shared/{MonthStrip,ShowPrice}.tsx',
    'backend/internal/api/handlers/catalog/show*.go',
  ],
  'pages/submit-show.spec.ts': ['frontend/app/shows/submit/**', 'frontend/components/forms/**', 'frontend/features/shows/components/{ShowForm,AIFormFiller,show-form-utils}*'],
  'pages/topbar-layout.spec.ts': NAV,
  'pages/venue-detail.spec.ts': VENUE_DETAIL,
  'pages/venues-mini-atlas.spec.ts': ['frontend/app/venues/page.tsx', 'frontend/features/venues/**', 'frontend/features/scenes/components/{RoomsMapCanvas,roomsMap}*'],
  'pages/venues.spec.ts': ['frontend/app/venues/page.tsx', 'frontend/features/venues/**', ...CITY_FILTER],
}

/**
 * Paths nearly every page depends on. A change here runs the @smoke set
 * (what a pull request's CI runs) on top of any spec an entry names.
 */
export const SHARED: readonly string[] = [
  'frontend/app/{layout.tsx,globals.css}',
  'frontend/components/{layout,shared,ui}/**',
  'frontend/lib/**',
  'frontend/{proxy.ts,next.config.ts,bun.lock,playwright.config.ts}',
  'frontend/e2e/*',
  'frontend/e2e/fixtures/**',
  'backend/internal/api/{routes,middleware}/**',
  'backend/internal/api/handlers/shared/**',
]
