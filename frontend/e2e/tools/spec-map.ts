/**
 * Which browser specs to run for a changed path. Globs are over repository
 * paths. Every spec under e2e/ has an entry and every glob matches a tracked
 * file; tests-for-change.test.ts checks both. A spec that is itself changed always
 * runs, so no entry lists its own file.
 *
 * An entry names the pages a spec opens and the components those pages exist
 * to show. Code that nearly every page renders belongs in no entry: listing it
 * would select most of the suite for any change, and main runs the suite.
 */

const API = 'backend/internal/api/handlers'
const SERVICES = 'backend/internal/services'

const SHOWS = [
  'frontend/features/shows/{components,hooks}/**',
  'frontend/features/shows/*.{ts,tsx}',
  `${API}/catalog/show*.go`,
  `${SERVICES}/catalog/show*.go`,
]
const SHOW_LIST = ['frontend/app/shows/page.tsx', ...SHOWS]
const SHOW_DETAIL = ['frontend/app/shows/[slug]/page.tsx', ...SHOWS]
const VENUE_DETAIL = ['frontend/app/venues/[slug]/**', 'frontend/features/venues/**', `${API}/catalog/venue*.go`, `${SERVICES}/catalog/venue*.go`]
const ARTIST_DETAIL = ['frontend/app/artists/**', 'frontend/features/artists/**', `${API}/catalog/artist*.go`, `${SERVICES}/catalog/artist*.go`]
const HOME = [
  'frontend/app/page.tsx',
  'frontend/app/_components/**',
  'frontend/features/home/**',
  'frontend/features/shows/components/HomeShowList*',
  `${SERVICES}/explore/**`,
]
const ATLAS = ['frontend/app/atlas/**', 'frontend/features/scenes/**', 'frontend/lib/atlasMapReady*', `${API}/catalog/scene*.go`, `${SERVICES}/catalog/scene*.go`]
const LIBRARY = [
  'frontend/app/library/**',
  'frontend/features/library/**',
  'frontend/features/shows/components/SavedShowRow.tsx',
  'frontend/features/shows/hooks/useSavedShows.ts',
  `${SERVICES}/engagement/{follow,saved_release,saved_show}.go`,
]
const SETTINGS = ['frontend/app/settings/**', 'frontend/features/settings/**']
/** The cards on /profile?tab=settings, which the auth feature owns. */
const PROFILE_SETTINGS = ['frontend/app/profile/**', 'frontend/features/auth/components/settings/**', `${SERVICES}/user/**`]
const COLLECTIONS = ['frontend/app/collections/**', 'frontend/features/collections/**', `${API}/community/collection*.go`, `${SERVICES}/community/collection.go`]
const AUTH = [
  'frontend/app/auth/**',
  'frontend/features/auth/*',
  'frontend/features/auth/{components/*,hooks/**}',
  `${API}/auth/**`,
  `${SERVICES}/auth/**`,
]
const NAV = ['frontend/components/layout/**', 'frontend/lib/nav-mode.ts']
const CITY_FILTER = ['frontend/components/filters/**']
const SAVE = ['frontend/components/shared/{SaveButton,FirstSaveHint,batchedSaveData}*', `${API}/engagement/saved_show*.go`, `${SERVICES}/engagement/saved_show.go`]
const CALENDAR = [
  'frontend/features/collections/components/saved-shows-calendar/**',
  'frontend/features/collections/lib/calendar*',
  'frontend/features/auth/hooks/useCalendarFeed.ts',
  `${API}/engagement/{calendar,saved_shows_calendar}*.go`,
  `${SERVICES}/engagement/{calendar,show_calendar}*.go`,
]

export const SPEC_MAP: Record<string, readonly string[]> = {
  'admin/admin-guard.spec.ts': ['frontend/app/admin/{layout,admin-guard,page}.tsx', 'frontend/features/auth/**'],
  'admin/pending-shows.spec.ts': ['frontend/app/admin/pending-shows/**', 'frontend/features/shows/admin/**', 'frontend/lib/hooks/admin/useAdminShows*', `${API}/admin/admin_shows.go`, `${SERVICES}/catalog/show.go`],
  'admin/verify-venue.spec.ts': ['frontend/app/admin/unverified-venues/**', 'frontend/lib/hooks/admin/useAdminVenues*', `${API}/admin/admin_venues.go`, `${SERVICES}/catalog/venue.go`],

  'auth/delete-account.spec.ts': [...AUTH, ...PROFILE_SETTINGS],
  'auth/login.spec.ts': AUTH,
  'auth/magic-link.spec.ts': [...AUTH, 'frontend/lib/magic-link.ts'],
  'auth/oauth-google-new-identity.spec.ts': [...AUTH, ...HOME],
  'auth/oauth-google.spec.ts': AUTH,
  'auth/passkey.spec.ts': [...AUTH, ...PROFILE_SETTINGS],
  'auth/password-reset.spec.ts': [...AUTH, 'frontend/lib/password-reset.ts'],
  'auth/recover.spec.ts': AUTH,
  'auth/register.spec.ts': AUTH,
  'auth/verify-email.spec.ts': [...AUTH, 'frontend/app/verify-email/**'],

  'pages/add-to-collection.spec.ts': [...COLLECTIONS, 'frontend/components/shared/AddToCollectionButton.tsx'],
  'pages/app-icons.spec.ts': ['frontend/app/{manifest.ts,layout.tsx,apple-icon.png}', 'frontend/next.config.ts', 'frontend/public/**/*icon*'],
  'pages/artist-detail.spec.ts': [...ARTIST_DETAIL, ...SHOW_LIST, 'frontend/app/shows/[slug]/page.tsx'],
  'pages/artist-short-lists.spec.ts': [
    'frontend/features/artists/components/RelatedArtists.tsx',
    'frontend/features/radio/{components/AsHeardOn,hooks/useAsHeardOn}*',
    'frontend/features/artists/components/ArtistDetail.tsx',
    'frontend/components/shared/{LoadFailedStatus,LoadMoreBracket,ShowAllInPlace,ShowNextPage,focusListRow,showAllLink,useFocusNewRows}*',
    'frontend/lib/pagedList.ts',
  ],
  'pages/atlas-credit.spec.ts': ATLAS,
  'pages/atlas-sheets.spec.ts': ATLAS,
  'pages/atlas.spec.ts': [...ATLAS, 'frontend/components/layout/nav/**'],
  'pages/city-filter-mobile.spec.ts': [...CITY_FILTER, 'frontend/features/home/components/NearbyCityControl.tsx', 'frontend/app/{shows,venues}/page.tsx', 'frontend/app/page.tsx'],
  'pages/city-filter.spec.ts': [...CITY_FILTER, ...SHOW_LIST, 'frontend/components/shared/Pagination.tsx'],
  'pages/collection.spec.ts': [
    ...LIBRARY,
    'frontend/features/releases/**',
    'frontend/components/shared/{ReleaseSaveButton,SaveButton}*',
    `${API}/engagement/{saved_release,saved_show,scene_follow}.go`,
  ],
  'pages/command-palette-groups.spec.ts': ['frontend/components/layout/CommandPalette.tsx', 'frontend/components/ui/command.tsx'],
  'pages/command-palette-radio.spec.ts': [
    'frontend/components/layout/CommandPalette.tsx',
    'frontend/components/ui/command.tsx',
    `${API}/catalog/radio_search.go`,
    `${SERVICES}/catalog/radio_search.go`,
  ],
  'pages/command-popover-keyboard.spec.ts': [
    'frontend/components/ui/command.tsx',
    'frontend/features/scenes/components/AtlasSearch.tsx',
    ...CITY_FILTER,
  ],
  'pages/comments.spec.ts': ['frontend/features/comments/**', ...VENUE_DETAIL, `${API}/engagement/comment*.go`, `${SERVICES}/engagement/comment*.go`],
  'pages/content-detail.spec.ts': [
    'frontend/app/{releases,labels}/**',
    'frontend/features/{releases,labels}/**',
    'frontend/components/seo/**',
    'frontend/lib/seo/**',
    `${API}/catalog/{release,label}*.go`,
    `${SERVICES}/catalog/{release,label}*.go`,
  ],
  'pages/create-collection-phone.spec.ts': [...COLLECTIONS, 'frontend/components/shared/ScrollingTabsList.tsx', 'frontend/lib/hooks/common/useTrailingOverflow.ts', 'frontend/components/ui/sheet.tsx'],
  'pages/cursor.spec.ts': ['frontend/app/globals.css', 'frontend/components/ui/**', 'frontend/components/shared/BracketLink.tsx'],
  'pages/density-toolbar-phone.spec.ts': [
    'frontend/components/shared/DensityToggle.tsx',
    'frontend/features/tags/components/TagFacetSheet.tsx',
    'frontend/features/{artists/components/Artist,festivals/components/Festival,releases/components/Release,shows/components/Show}List.tsx',
    'frontend/features/collections/components/CollectionItemsList.tsx',
  ],
  'pages/follow-and-save.spec.ts': [
    ...LIBRARY,
    ...SAVE,
    'frontend/components/shared/Follow*',
    `${API}/engagement/follow*.go`,
  ],
  'pages/former-slugs.spec.ts': [
    'frontend/proxy.ts',
    'frontend/app/{artists,venues}/[slug]/**',
    `${API}/catalog/{artist,venue}.go`,
    `${SERVICES}/catalog/{artist_merge,venue_merge,entity_former_slugs}.go`,
    `${API}/admin/admin_venues.go`,
  ],
  'pages/graph.spec.ts': ['frontend/app/graph/**', 'frontend/features/graph/**', 'frontend/components/graph/**', 'frontend/features/discovery/**', 'frontend/next.config.ts', `${SERVICES}/catalog/graph_*.go`],
  'pages/home-bar-mark.spec.ts': [...HOME, 'frontend/components/layout/TopBar.tsx'],
  'pages/home-nameplate-rig.spec.ts': HOME,
  'pages/home.spec.ts': [...HOME, ...SAVE, 'frontend/components/layout/{Footer.tsx,TopBar.tsx,nav/**}', `${API}/explore/**`],
  'pages/label-detail.spec.ts': [
    'frontend/app/labels/**',
    'frontend/features/labels/**',
    'frontend/components/shared/MusicEmbed.tsx',
    `${API}/catalog/label*.go`,
    `${SERVICES}/catalog/label*.go`,
  ],
  'pages/labels-list.spec.ts': [
    'frontend/app/labels/page.tsx',
    'frontend/features/labels/{api,labelList,listFirstScreen}.ts',
    'frontend/features/labels/components/Label{List,ListTable,Search}.tsx',
    'frontend/features/labels/hooks/useLabels.ts',
    'frontend/components/shared/stackedTable.ts',
    'frontend/features/shows/hooks/useHomeShowCitySelection.ts',
    `${API}/catalog/label*.go`,
    `${SERVICES}/catalog/label*.go`,
  ],
  'pages/library-calendar.spec.ts': [...LIBRARY, ...CALENDAR],
  'pages/my-submissions.spec.ts': ['frontend/app/contribute/**', 'frontend/app/library/page.tsx', 'frontend/features/contributions/**', 'frontend/features/shows/{components/ShowSubmissions*,hooks/useMySubmissions*}', 'frontend/components/shared/SubmissionSuccessDialog.tsx'],
  'pages/nav-layout.spec.ts': [...NAV, 'frontend/app/settings/appearance/**'],
  'pages/nav-shortcuts-bars.spec.ts': NAV,
  'pages/nav-shortcuts-editor.spec.ts': [...NAV, ...SETTINGS],
  'pages/navigation.spec.ts': [
    'frontend/app/{shows,artists,venues}/**',
    'frontend/features/{shows,artists,venues}/components/**',
    'frontend/components/shared/{Breadcrumb,EntityDetailLayout}.tsx',
  ],
  'pages/not-found.spec.ts': [
    'frontend/proxy.ts',
    'frontend/next.config.ts',
    'frontend/app/**/not-found.tsx',
    'frontend/app/global-not-found.tsx',
    'frontend/components/layout/{AppDocument,SiteFrame,NotFoundSlot,PrerenderedPathname}.tsx',
    'frontend/app/{artists,collections,festivals,labels,radio,releases,scenes,shows,tags,venues}/**',
  ],
  'pages/notifications.spec.ts': ['frontend/app/notifications/**', 'frontend/features/notifications/**'],
  'pages/private-collection-owner.spec.ts': [...COLLECTIONS, 'frontend/proxy.ts', `${SERVICES}/catalog/entity_existence.go`],
  'pages/profile.spec.ts': [...PROFILE_SETTINGS, 'frontend/features/profile/**'],
  'pages/protected-routes.spec.ts': [
    'frontend/proxy.ts',
    'frontend/app/{library,submissions,settings}/**',
    'frontend/app/contribute/submissions/**',
    'frontend/features/auth/**',
  ],
  'pages/radio.spec.ts': ['frontend/proxy.ts', 'frontend/app/radio/**', 'frontend/features/radio/**', `${API}/catalog/radio*.go`, `${SERVICES}/catalog/radio*.go`],
  'pages/save-show.spec.ts': [...SAVE, ...SHOW_DETAIL],
  'pages/saved-shows-calendar-panel.spec.ts': [...SAVE, ...CALENDAR, 'frontend/app/shows/[slug]/page.tsx'],
  'pages/settings-calendar-card.spec.ts': [...PROFILE_SETTINGS, ...CALENDAR],
  'pages/settings-favorite-cities.spec.ts': [
    ...PROFILE_SETTINGS,
    ...CITY_FILTER,
    'frontend/features/auth/hooks/{useFavoriteCities,profilePreferenceCache}.ts',
    `${API}/auth/user_preferences.go`,
  ],
  'pages/settings-hub.spec.ts': [...SETTINGS, ...PROFILE_SETTINGS, 'frontend/next.config.ts'],
  'pages/show-detail.spec.ts': SHOW_DETAIL,
  'pages/show-list-actions.spec.ts': [...SHOW_LIST, ...SAVE],
  'pages/shows.spec.ts': [
    ...SHOW_LIST,
    'frontend/app/shows/[slug]/[month]/**',
    'frontend/components/shared/{MonthStrip,ShowPrice}.tsx',
  ],
  'pages/submit-show.spec.ts': ['frontend/app/shows/submit/**', 'frontend/components/forms/**', 'frontend/features/shows/components/{ShowForm,AIFormFiller,show-form-utils}*'],
  'pages/topbar-layout.spec.ts': NAV,
  'pages/venue-detail.spec.ts': [...VENUE_DETAIL, ...SHOW_LIST, 'frontend/app/shows/[slug]/page.tsx'],
  'pages/venues-mini-atlas.spec.ts': ['frontend/app/venues/page.tsx', 'frontend/features/venues/**', 'frontend/features/scenes/components/{RoomsMapCanvas,roomsMap}*'],
  'pages/venues.spec.ts': ['frontend/app/venues/page.tsx', 'frontend/features/venues/**', 'frontend/components/shared/Pagination.tsx', ...CITY_FILTER],
}
