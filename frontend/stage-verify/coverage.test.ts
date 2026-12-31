import { describe, expect, it } from 'vitest'
import { affectedEntries, globToRegExp, isUserFacing, matchesAny } from './coverage'
import { loadEntries } from './entry'

describe('globToRegExp', () => {
  it.each([
    ['frontend/app/**', 'frontend/app/page.tsx', true],
    ['frontend/app/**', 'frontend/app/venues/[slug]/page.tsx', true],
    ['frontend/app/**', 'frontend/application.ts', false],
    ['frontend/features/*/index.ts', 'frontend/features/venues/index.ts', true],
    ['frontend/features/*/index.ts', 'frontend/features/venues/components/index.ts', false],
    ['**/*_test.go', 'backend/x_test.go', true],
    ['**/*_test.go', 'x_test.go', true],
    ['**/*.{test,spec}.{ts,tsx}', 'frontend/a/b.test.tsx', true],
    ['**/*.{test,spec}.{ts,tsx}', 'frontend/a/b.spec.ts', true],
    ['**/*.{test,spec}.{ts,tsx}', 'frontend/a/btest.tsx', false],
    ['backend/internal/services/notification/email*.go', 'backend/internal/services/notification/email_layout.go', true],
    ['backend/internal/services/notification/email*.go', 'backend/internal/services/notification/sub/email.go', false],
    ['frontend/a?.ts', 'frontend/ab.ts', true],
    ['frontend/a?.ts', 'frontend/a/.ts', false],
    ['frontend/types/api.d.ts', 'frontend/types/apixd.ts', false],
  ])('%s against %s is %s', (glob, path, want) => {
    expect(globToRegExp(glob).test(path)).toBe(want)
  })

  it('refuses an unclosed choice', () => {
    expect(() => globToRegExp('frontend/{a,b')).toThrow(/unclosed/)
  })
})

describe('isUserFacing', () => {
  it.each([
    ['frontend/app/notifications/page.tsx', true],
    ['frontend/app/globals.css', true],
    ['frontend/features/venues/components/VenueShowsList.tsx', true],
    ['frontend/components/shared/SaveButton.tsx', true],
    ['frontend/lib/hooks/common/useUrlHash.ts', true],
    ['frontend/lib/utils/timeUtils.ts', true],
    ['frontend/lib/sitemap-prerender/check.ts', true],
    // a route named testing stays user-facing: the testing/ helper exclusion is limited to frontend/lib
    ['frontend/app/testing/page.tsx', true],
    ['backend/internal/api/handlers/catalog/venue.go', true],
    ['backend/internal/api/routes/venues.go', true],
    ['backend/internal/services/contracts/catalog.go', true],
    ['backend/internal/services/notification/email_templates.go', true],
    ['backend/internal/services/auth/email_outbox.go', true],
    ['backend/internal/services/shared/show_display_title.go', true],
    ['backend/internal/services/shared/show_display_title_test.go', false],
    ['backend/internal/services/shared/user_resolver.go', false],
    ['backend/internal/services/notification/venue_follow_notify.go', true],
    ['backend/internal/services/notification/filter_service.go', true],
    ['frontend/features/radio/lib/radioPlay.testutil.ts', false],
    ['frontend/features/shows/showRails.fixtures.ts', false],
    ['frontend/features/comments/hooks/commentFixtures.ts', false],
    ['backend/internal/api/handlers/auth/testdata/return_to_corpus.json', false],
    ['backend/internal/services/catalog/venue.go', false],
    // tests and generated mocks next to user-facing code
    ['frontend/app/notifications/page.test.tsx', false],
    ['frontend/features/venues/alertDay.test.ts', false],
    ['backend/internal/api/handlers/catalog/venue_announced_shows_test.go', false],
    ['backend/internal/api/handlers/shared/testhelpers/mocks_gen.go', false],
    ['backend/internal/api/handlers/gen/gen_mocks.go', false],
    // tests and test helpers inside frontend/lib
    ['frontend/lib/hooks/common/useUrlHash.test.ts', false],
    ['frontend/lib/hydration/testing/trustedEvents.ts', false],
    ['frontend/lib/og/test-helpers.ts', false],
    ['frontend/lib/seo/test-helpers.ts', false],
    // deliberately left out
    ['frontend/types/api.d.ts', false],
    ['frontend/stage-verify/cli.ts', false],
    ['frontend/proxy.ts', false],

    ['backend/db/migrations/000001_init.up.sql', false],
    ['backend/cmd/stage-seed/main.go', false],
    ['.claude/skills/psy-stage-verify/SKILL.md', false],
  ])('%s is %s', (path, want) => {
    expect(isUserFacing(path)).toBe(want)
  })
})

describe('affectedEntries', () => {
  const venue = { name: 'venues.venue-page', covers: ['frontend/features/venues/**', 'frontend/app/venues/**'] }
  const alert = { name: 'venues.alert-arrival', covers: ['frontend/features/venues/**'] }
  const bell = { name: 'notifications.bell', covers: ['frontend/features/notifications/**'] }
  const entries = [venue, alert, bell]

  it('runs every entry that covers a changed user-facing path, both when two cover it', () => {
    const a = affectedEntries(['frontend/features/venues/components/VenueShowsList.tsx'], entries)
    expect(a.run.map(r => r.entry.name)).toEqual(['venues.venue-page', 'venues.alert-arrival'])
    expect(a.uncovered).toEqual([])
  })

  it('counts a renamed file by its old and new paths, so either side selects the entry', () => {
    // git log --no-renames lists a rename as a deletion and an addition.
    const a = affectedEntries(['frontend/features/notifications/Old.tsx', 'frontend/features/shows/New.tsx'], entries)
    expect(a.run.map(r => r.entry.name)).toEqual(['notifications.bell'])
    expect(a.uncovered).toEqual(['frontend/features/shows/New.tsx'])
  })

  it('counts a deleted file like a changed one', () => {
    const a = affectedEntries(['frontend/app/venues/[slug]/page.tsx'], entries)
    expect(a.run.map(r => r.entry.name)).toEqual(['venues.venue-page'])
  })

  it('runs nothing and lists nothing uncovered for a change to tests only, even inside a covered folder', () => {
    const a = affectedEntries(['frontend/features/venues/alertDay.test.ts', 'backend/internal/api/handlers/catalog/venue_test.go'], entries)
    expect(a.run).toEqual([])
    expect(a.uncovered).toEqual([])
    expect(a.notUserFacing).toHaveLength(2)
  })

  it('lists user-facing paths no entry covers, once each, sorted', () => {
    const a = affectedEntries(['frontend/app/zz/page.tsx', 'frontend/app/aa/page.tsx', 'frontend/app/aa/page.tsx', ''], entries)
    expect(a.uncovered).toEqual(['frontend/app/aa/page.tsx', 'frontend/app/zz/page.tsx'])
  })

  describe('with the committed entries', () => {
    const { entries, problems } = loadEntries()

    it('loads every entry, so the cases below run against all of them', () => {
      expect(problems).toEqual([])
      expect(entries.length).toBeGreaterThan(0)
    })

    it('runs the entries whose transitions read the URL fragment for a change to useUrlHash', () => {
      const a = affectedEntries(['frontend/lib/hooks/common/useUrlHash.ts'], entries)
      expect(a.run.map(r => r.entry.name)).toEqual(
        expect.arrayContaining(['library.saved-shows', 'notifications.venue-alert', 'settings.calendar', 'venues.alert-arrival'])
      )
      expect(a.uncovered).toEqual([])
    })

    it('runs the party nights entry for a change to how a bill without an artist is read or printed', () => {
      const a = affectedEntries(['frontend/features/shows/billView.ts', 'frontend/features/shows/components/PlainNames.tsx'], entries)
      expect(a.run.map(r => r.entry.name)).toContain('shows.party-nights')
      expect(a.uncovered).toEqual([])
    })

    it('runs every entry whose checks read a venue alert date for a change to the date formatters', () => {
      const a = affectedEntries(['frontend/lib/utils/timeUtils.ts'], entries)
      expect(a.run.map(r => r.entry.name)).toEqual(expect.arrayContaining(['notifications.bell-venue-alert', 'venues.alert-arrival']))
    })

    it('lists a shared module no entry covers as user-facing and uncovered, so no entry covers frontend/lib as a whole', () => {
      // A path no real module has, so no entry can rightly cover it.
      const unexercised = 'frontend/lib/no-entry-exercises-this-module.ts'
      const a = affectedEntries([unexercised], entries)
      expect(a.run).toEqual([])
      expect(a.uncovered).toEqual([unexercised])
      expect(a.notUserFacing).toEqual([])
    })
  })

  it('matchesAny is false for no globs', () => {
    expect(matchesAny('frontend/app/page.tsx', [])).toBe(false)
  })
})
