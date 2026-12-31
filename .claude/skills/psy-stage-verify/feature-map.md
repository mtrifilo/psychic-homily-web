# Feature map

Generated from `frontend/stage-verify/features/*.json` by `cd frontend && bun stage-verify/cli.ts map`. Do not edit this page: change the entries and run `map` again (a unit test fails while the two differ). The manual is `SKILL.md` in this folder.

22 features in 11 areas. Run one with `bun stage-verify/cli.ts entry <name> --target stage --out <dir>`; `affected` lists the entries a set of changed paths calls for.

Each step is written the way the driver reports it. `{seed.<key>}` is a value from the seed scenario's result line, filled in when the entry runs.

## admin

### Admin console

`admin.console` · roles: admin · refused for: user, visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /admin`

**What is checked** (every role, theme and width)

- `expect visible role=heading name="Admin Console"`
- `expect url path=/admin`
- `screenshot console`

**Refused for user**

1. `goto /admin`
2. `expect url path=/`
3. `expect visible role=main`
4. `expect absent role=heading name="Admin Console"`

**Refused for visitor**

1. `goto /admin`
2. `expect url path=/auth`
3. `expect visible text="Sign in to your account"`
4. `expect absent role=heading name="Admin Console"`

**Covers** `frontend/app/admin/**`, `frontend/features/admin/**`, `frontend/lib/auth-href.ts`, `frontend/lib/hooks/common/useAuthRouteGuard.ts`

Notes: A signed-in non-admin sees Access Denied for a moment and is sent home; a visitor is sent to sign in.

## comments

### Field notes and discussions stay hidden while their switches are off

`comments.hidden-features` · roles: visitor, user · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /shows/2026-11-01-squirrel-flower-at-valley-bar`

**What is checked** (every role, theme and width)

- `expect visible role=heading name~/Squirrel Flower/ nth=0`
- `expect visible testId="show-provenance-footer"`
- `expect absent testId="field-notes-section"`
- `expect absent testId="comment-thread"`
- `screenshot show`
- `goto /venues/valley-bar-phoenix-az`
- `expect visible role=heading name="Valley Bar"`
- `expect absent testId="comment-thread"`
- `expect visible text="Past shows"`
- `screenshot venue`

**Covers** `frontend/lib/featureSwitches.ts`, `frontend/features/comments/**`, `frontend/features/shows/components/ShowDetail.tsx`, `backend/internal/api/routes/feature_gates.go`, `backend/internal/api/routes/comments.go`

Notes: Stage runs with NEXT_PUBLIC_DISCUSSIONS_ENABLED and NEXT_PUBLIC_FIELD_NOTES_ENABLED unset (and the backend's DISCUSSIONS_ENABLED and FIELD_NOTES_ENABLED), so both features are off: no field notes and no Discussion on a past show, which is where a field note could be written, and no Discussion on a venue. If the owner turns a switch on for stage, this entry fails by design: change or retire it then. The show is a catalogue show at Valley Bar (past, so field notes would be open on it). An isolated local stack turns both switches on unless stack-up.sh runs with --hidden-features-off; a shared stack follows the dev backend's DISCUSSIONS_ENABLED and FIELD_NOTES_ENABLED.

## home

### The signed-in home nameplate as the rig, with its pause button

`home.nameplate-rig` · roles: user · refused for: visitor · seed: none · widths: 1440 only

**How to reach it**

1. `goto /`
2. `expect visible within(role=main) role=img name="Psychic Homily"`

**What is checked** (every role, theme and width)

- `expect visible role=button name="Pause animation"`
- `expect aria-pressed of role=button name="Pause animation" missing`
- `screenshot running`
- `click role=button name="Pause animation"`
- `expect visible role=button name="Play animation"`
- `screenshot paused`
- `wait 2500ms`
- `goto /`
- `expect visible role=button name="Play animation"`
- `click role=button name="Play animation"`
- `expect visible role=button name="Pause animation"`
- `wait 2500ms`
- `goto /`
- `expect visible role=button name="Pause animation"`

**Transition `leave-and-back`** (after reaching it; once, first theme, first width)

1. `goto /shows`
2. `expect url path=/shows`
3. `expect visible role=main`
4. `expect absent role=button name="Pause animation"`
5. `back`
6. `expect visible role=button name="Pause animation"`

**Refused for visitor**

1. `goto /`
2. `expect visible role=link name="login / sign-up"`
3. `expect absent role=button name="Pause animation"`
4. `expect absent role=button name="Play animation"`

**Covers** `frontend/features/home/components/HomeNameplate.tsx`, `frontend/features/home/components/HomeNameplateRig.tsx`, `frontend/features/home/components/NameplatePauseButton.tsx`, `frontend/features/home/hooks/useNameplatePreferences.ts`, `frontend/features/home/nameplatePreferences.ts`, `frontend/features/home/components/scrying-grid/**`

Notes: The checks press the button twice and reload after each press: the reload is the proof that each press was saved to the account and read back (a failed save keeps the page paused but the reload shows the stored value), and the account ends where it started (moving). Each reload waits after its press, and the step says for how long. The page repaints from the press at once and shows nothing when the save is confirmed, so there is nothing to expect, and a reload that comes before the request has reached the server drops the press: on stage on 2026-12-19 an immediate reload lost it and a reload 300 ms later kept it (one sample each). The server finishes a write it has received even when the browser has gone, so the wait covers the sending, not the answer. Its length is several times that one sample, not a measured bound. If the second press fails to save, the account stays paused: the next run then fails its first check, which expects Pause animation, and pressing Play once by hand puts it back. A stage account that hid the button in Settings fails the first check for that reason, not for a defect. The driver cannot see motion: whether the letters breathe, strike or stand still, the arrival chase, hover light and click strikes are checked by hand, headed, since a headless run may have no WebGL2 and draws the Canvas 2D fallback. Reduced motion is not emulated here; that state (no button, still mark) is covered by unit tests and the PR's screenshots. From sm only: on a phone the top bar carries the mark and there is no button.

### Venues near you, on the signed-in home

`home.nearby-venues` · roles: user · refused for: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /`
2. `expect visible role=heading name~/^Shows/`
3. `scroll testId="home-nearby-venues"`

**What is checked** (every role, theme and width)

- `expect visible within(testId="home-nearby-venues") role=heading name~/^Venues/`
- `expect visible within(testId="home-nearby-venues") text~/\d+ rooms? · \d+ with shows coming up/`
- `expect visible testId="nearby-venues-map"`
- `expect visible within(testId="home-nearby-venues") role=link name~/^All venues in /`
- `expect visible within(testId="home-nearby-venues") role=button name~/^Change city, now /`
- `expect visible within(testId="home-nearby-venues") role=link name~/ in the Atlas/`
- `expect visible within(testId="nearby-venues-map") css="canvas.maplibregl-canvas, [data-testid='nearby-venues-map-unavailable']"`
- `expect absent within(testId="home-nearby-venues") css=".animate-pulse"`
- `expect data-state of testId="home-nearby-venues" = "ready"`
- `screenshot section`

**Refused for visitor** (at 1440)

1. `goto /`
2. `expect visible role=link name="login / sign-up"`
3. `expect absent testId="home-nearby-venues"`

**Covers** `frontend/features/home/components/nearby-venues/**`, `frontend/features/home/nearbyVenues.ts`, `frontend/features/home/sections.ts`, `frontend/features/scenes/components/RoomsMapCanvas.tsx`, `frontend/features/scenes/components/roomsMapStyle.ts`, `frontend/features/scenes/components/roomsMapReveal.ts`, `frontend/features/scenes/components/venuePinLayer.ts`

Notes: The section's city comes from the account's favourites, else its location, which the driver fixes to the test location (Tucson, AZ; stage-verify/testLocation.ts), so every run opens on it while stage lists an upcoming show there; without one the app falls back to the city with the most shows. A city with no rooms renders no section, so the first check can fail for want of rooms there, not for a defect. The subline check proves the area's rooms were read. Before the section screenshot the entry waits for the map pane to leave its placeholder: a MapLibre canvas or the unavailable state is in the pane, no skeleton is left in the section (the map's is lifted once the style has painted), and the section is still ready, so a section that left the screen cannot pass the skeleton check. The driver cannot click a point on the map, so the card, the tooltip and the pan are checked by hand. A headless run has no WebGL, so the box may show the map-unavailable state, which this entry accepts: a canvas defect that throws on mount shows the same state, and only a headed run (--headed) proves the map draws.

### The signed-in home's mark in the phone top bar, as the rig

`home.phone-bar-mark` · roles: user · refused for: visitor · seed: none · widths: 390 only

**How to reach it**

1. `goto /`
2. `expect visible within(role=link name="Psychic Homily, home") role=img name="Psychic Homily"`

**What is checked** (every role, theme and width)

- `expect href of role=link name="Psychic Homily, home" = "/"`
- `expect absent role=button name="Pause animation"`
- `expect absent role=button name="Play animation"`
- `screenshot bar`

**Transition `leave-and-back`** (after reaching it; once, first theme, 390)

1. `goto /shows`
2. `expect url path=/shows`
3. `expect visible role=main`
4. `expect absent within(role=link name="Psychic Homily, home") role=img name="Psychic Homily"`
5. `back`
6. `expect visible within(role=link name="Psychic Homily, home") role=img name="Psychic Homily"`

**Refused for visitor**

1. `goto /`
2. `expect visible role=link name="Psychic Homily, home"`
3. `expect absent within(role=link name="Psychic Homily, home") role=img name="Psychic Homily"`

**Covers** `frontend/components/layout/TopBar.tsx`, `frontend/features/home/components/HomeBarMark.tsx`, `frontend/features/home/hooks/useNameplatePreferences.ts`, `frontend/features/home/nameplatePreferences.ts`, `frontend/features/home/components/scrying-grid/**`

Notes: Phones only: from sm the bar is as shipped and the nameplate carries the rig (home.nameplate-rig). The driver cannot see motion, so it checks what it can: signed in on / at 390 the bar's home link holds the mark, the link goes home, and no pause or play control shows anywhere on the page; a visitor's bar holds no mark. Checked by hand, headed (a headless run may have no WebGL2 and draws the Canvas 2D fallback): the arrival chase and its strike once per tab, then only the breath with no strike over a minute; a tap strikes where it lands and the page stays on home; leaving home and coming back, and a reload, play no second arrival; with motion off in Settings (the Home page motion card) the mark is still and a tap still strikes; under reduced motion the mark is still and a tap does not strike. It changes no account state. The account must have motion on for the hand checks of the breath; the driver's checks pass either way.

## labels

### A label's page: profile lines, roster opened in place, catalog

`labels.label-page` · roles: visitor, user · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /labels`
2. `click role=link name~/^Matador Records/ nth=0`
3. `expect url path=/labels/matador-records`
4. `expect visible role=heading name="Matador Records"`

**What is checked** (every role, theme and width)

- `expect text of testId="label-identity-line" ~/\b\d{3} artists/`
- `expect href of within(role=definition) role=link name="New York City" ~/^/scenes/[a-z-]+$/`
- `expect text of role=definition has(role=link name="New York City") ~/New York City · London( ·|$)/`
- `expect absent role=link name="London"`
- `expect count of css="a[href*='/scenes/undefined']" = 0`
- `screenshot top`
- `expect count of within(role=list name="Roster") css="li" = 12`
- `scroll role=button name~/^Show all \d+ artists/`
- `screenshot roster-summary`
- `click role=button name~/^Show all \d+ artists/`
- `expect visible text~/^Showing 100 of \d{3} artists$/`
- `expect count of within(role=table name="Roster") css="tbody tr" = 100`
- `scroll text~/^Showing 100 of \d{3} artists$/`
- `screenshot roster-open`
- `goto /labels/dais-records`
- `expect visible role=heading name="Dais Records"`
- `expect count of within(role=table name="Catalog") css="tbody tr" = 10`
- `expect href of role=link name~/^Show all \d+ releases/ ~/^/releases\?label_id=\d+$/`
- `scroll role=link name~/^Show all \d+ releases/`
- `screenshot catalog`

**Transition `city-and-back`** (after reaching it; once, first theme, first width)

1. `click within(role=definition) role=link name="New York City"`
2. `expect url path~/^/scenes/[a-z-]+$/`
3. `expect visible role=heading name~/New York City/`
4. `back`
5. `expect url path=/labels/matador-records`
6. `expect visible role=heading name="Matador Records"`

**Transition `roster-next-page`** (after reaching it; once, first theme, 390)

1. `click role=button name~/^Show all \d+ artists/`
2. `click role=button name~/Show next 100/`
3. `expect visible text~/^Showing 200 of \d{3} artists$/`
4. `expect count of within(role=table name="Roster") css="tbody tr" = 200`

**Covers** `frontend/app/labels/**`, `frontend/features/labels/api.ts`, `frontend/features/labels/labelPage.ts`, `frontend/features/labels/types.ts`, `frontend/features/labels/hooks/useLabelPage.ts`, `frontend/features/labels/components/Label{Detail,Description,Profile,Roster,Catalog}.tsx`, `frontend/components/shared/{showAllLink.ts,LoadFailedStatus.tsx,LoadMoreBracket.tsx,ShowAllInPlace.tsx,ShowNextPage.tsx}`, `frontend/lib/pagedList.ts`, `backend/internal/api/handlers/catalog/label_profile.go`, `backend/internal/api/routes/labels.go`, `backend/internal/services/contracts/label_profile.go`

Notes: Two catalogue labels on stage. Matador Records (271 artists, no releases) has linked cities and one without a scene page (London), so the line shows both kinds, and its roster takes three pages. Dais Records (921 releases) has the catalog. If London gets a scene page, or a stage restore changes the rosters, pick another label. Upcoming is not checked, so its components are not in covers: which label has shows moves with the calendar. The Bandcamp player is not checked: Bandcamp challenges stage.

### The labels list: rows, order, search

`labels.list` · roles: visitor, user · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /labels`
2. `expect visible role=heading name="Labels"`

**What is checked** (every role, theme and width)

- `expect visible within(role=table name="Labels") role=link name="Matador Records"`
- `expect aria-current of role=link name="Most upcoming shows" ~/^true$/`
- `screenshot most-shows`
- `click role=link name="A to Z"`
- `expect aria-current of role=link name="A to Z" ~/^true$/`
- `expect text of within(role=table name="Labels") css="tbody tr:first-child a" ~/^12XU$/`
- `screenshot a-to-z`
- `type role=textbox name="Search labels"`
- `expect visible text="No label matches \"zzqx\"."`
- `screenshot no-match`
- `type role=textbox name="Search labels"`
- `expect visible role=button name~/^Matador Records/ nth=0`

**Transition `label-and-back`** (after reaching it; once, first theme, first width)

1. `click role=link name="A to Z"`
2. `expect aria-current of role=link name="A to Z" ~/^true$/`
3. `click role=link name="Matador Records"`
4. `expect url path=/labels/matador-records`
5. `back`
6. `expect url path=/labels`
7. `expect aria-current of role=link name="A to Z" ~/^true$/`
8. `expect visible within(role=table name="Labels") role=link name="Matador Records"`

**Covers** `frontend/app/labels/page.tsx`, `frontend/features/labels/{api,labelList,listFirstScreen,types}.ts`, `frontend/features/labels/hooks/useLabels.ts`, `frontend/features/labels/components/Label{List,ListTable,Search}.tsx`, `backend/internal/api/handlers/catalog/{label,label_near_counts}.go`

Notes: The show counts and near counts are not checked: which label has shows on stage moves with the calendar, and on 2026-12-31 none had any.

## library

### The calendar steps page (/library/calendar) that "Email me the steps" opens

`library.calendar-steps` · roles: user · refused for: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /library/calendar`

**What is checked** (every role, theme and width)

- `expect visible role=heading name="Add your saved shows to Google Calendar"`
- `expect visible within(role=main) role=button name="Add to calendar"`
- `screenshot steps`

**Refused for visitor**

1. `goto /library/calendar`
2. `expect url path=/auth`
3. `expect visible text="Sign in to your account"`

**Covers** `frontend/app/library/calendar/**`, `frontend/features/collections/components/saved-shows-calendar/CalendarStepsPage.tsx`, `frontend/features/collections/components/saved-shows-calendar/calendarStepsPageCopy.ts`, `frontend/features/collections/components/saved-shows-calendar/useCalendarStepsPage.ts`, `frontend/features/collections/lib/calendarDevice.ts`, `frontend/lib/auth-href.ts`, `frontend/lib/hooks/common/useAuthRouteGuard.ts`, `frontend/lib/hooks/common/useHydrated.ts`, `backend/internal/api/handlers/engagement/calendar_steps.go`

Notes: Checks the state of an account with no calendar link, which is the stage test user's. Never click Add to calendar: it makes the private link (a write) and the page then shows its address, a credential in a screenshot. If the test user ever has a link, this entry fails at the button check; read the screenshots before publishing anything.

### Library lists the shows you saved, reached from the home page, with the calendar link

`library.saved-shows` · roles: user · refused for: visitor · seed: `saved-shows` · widths: 1440, 390

**How to reach it**

1. `goto /`
2. `expect visible role=region name="Your upcoming shows"`
3. `click within(role=region name="Your upcoming shows") role=link name~/^All \d+ saved shows in Library/`

**What is checked** (every role, theme and width)

- `expect url path=/library`
- `expect visible role=heading name="Library"`
- `expect count of within(role=region name="Upcoming") text="PSY Stage Test Venue {seed.instance} · Tucson, AZ" >= 1`
- `expect visible within(role=region name="Upcoming") role=button name~/Add to calendar/`
- `screenshot upcoming`

**Transition `calendar-arrive-leave-back-arrive`** (after reaching it; once, first theme, first width)

1. `goto /library#calendar-feed`
2. `expect focused within(role=region name="Upcoming") role=button name~/Add to calendar/`
3. `expect url path=/library hash=""`
4. `screenshot calendar-arrival`
5. `click within(role=region name="Upcoming") role=link name="PSY Stage Test Artist {seed.instance}-saved-shows-1" nth=0`
6. `expect url path~/^/shows//`
7. `expect visible role=heading name~/PSY Stage Test Artist {seed.instance}-saved-shows-1/`
8. `back`
9. `expect url path=/library`
10. `expect count of within(role=region name="Upcoming") text="PSY Stage Test Venue {seed.instance} · Tucson, AZ" >= 1`
11. `screenshot back-to-library`
12. `goto /library#calendar-feed`
13. `expect focused within(role=region name="Upcoming") role=button name~/Add to calendar/`
14. `expect url path=/library hash=""`
15. `screenshot calendar-arrival-again`

**Refused for visitor**

1. `goto /library`
2. `expect url path=/auth`
3. `expect visible text="Sign in to your account"`

**Covers** `frontend/app/library/page.tsx`, `frontend/features/library/**`, `frontend/features/home/components/SavedShowsModule.tsx`, `frontend/features/collections/components/saved-shows-calendar/SavedShowsCalendarLink.tsx`, `frontend/features/collections/components/saved-shows-calendar/calendarPanelArrival.ts`, `frontend/components/shared/SaveButton.tsx`, `frontend/components/shared/ScrollingTabsList.tsx`, `frontend/lib/auth-href.ts`, `frontend/lib/hooks/common/useAuthRouteGuard.ts`, `frontend/lib/hooks/common/useTrailingOverflow.ts`, `frontend/lib/hooks/common/useUrlHash.ts`, `backend/internal/api/handlers/engagement/saved_show.go`, `backend/internal/api/routes/saved_shows.go`

Notes: Never click [ Add to calendar ]: opening the panel makes the account's private calendar link when it has none (a write) and shows its address, which is a credential in a screenshot. The arrival fragment #calendar-feed only focuses the link and is removed from the address. The test user's saved shows come from every seeded instance, so the checks look for this instance's venue among them.

## notifications

### The bell's venue alert row lists the alert's shows, first five, then [Show all N]

`notifications.bell-venue-alert` · roles: user · seed: `venue-alert` · widths: 1440 only

**How to reach it**

1. `goto /`
2. `click role=button name~/^Notifications/`

**What is checked** (every role, theme and width)

- `expect visible within(role=dialog) role=link name="PSY Stage Test Venue {seed.instance}"`
- `expect text of within(role=dialog) role=listitem has(role=link name="PSY Stage Test Venue {seed.instance}") ~/added \d+ new shows/`
- `expect count of within(within(role=dialog) role=listitem has(role=link name="PSY Stage Test Venue {seed.instance}")) role=link name~/PSY Stage Test Artist {seed.instance}-venue-alert-\d/ = 5`
- `expect aria-expanded of within(within(role=dialog) role=listitem has(role=link name="PSY Stage Test Venue {seed.instance}")) role=button name~/^\[Show all \d+\]$/ = "false"`
- `screenshot row-collapsed`
- `click within(within(role=dialog) role=listitem has(role=link name="PSY Stage Test Venue {seed.instance}")) role=button name~/^\[Show all \d+\]$/`
- `expect aria-expanded of within(within(role=dialog) role=listitem has(role=link name="PSY Stage Test Venue {seed.instance}")) role=button name="[Show fewer]" = "true"`
- `expect count of within(within(role=dialog) role=listitem has(role=link name="PSY Stage Test Venue {seed.instance}")) role=link name~/PSY Stage Test Artist {seed.instance}-venue-alert-\d/ >= 6`
- `screenshot row-expanded`

**Covers** `frontend/features/notifications/components/NotificationBell.tsx`, `frontend/features/notifications/components/NotificationList.tsx`, `frontend/features/notifications/types.ts`, `frontend/components/layout/nav/UserMenu.tsx`, `frontend/lib/hydration/clickReplay.ts`, `frontend/lib/utils/timeUtils.ts`, `backend/internal/api/handlers/notification/**`, `backend/internal/services/contracts/notification*.go`, `backend/internal/services/notification/filter_service.go`, `backend/internal/services/notification/venue_follow_notify.go`, `backend/internal/services/shared/show_display_title.go`

Notes: The bell is hidden below the sm breakpoint, so the entry runs at 1440 only (the phone reaches the inbox through the Account tab). Opening the bell and the [Show all N] control mark nothing read; the venue and show links in the row do, so the entry never follows them. Needs an alert with more than five upcoming shows (the default seed has eleven). The seeded shows have no title, as real listings do not, so each line is matched by the act on its bill: a line that shows a date and no name fails the count.

### A venue alert: the home "From your library" line opens the inbox at the alert with its show list open

`notifications.venue-alert` · roles: user · seed: `venue-alert` · widths: 1440, 390

**How to reach it**

1. `goto /`
2. `expect visible role=region name="From your library"`

**What is checked** (every role, theme and width)

- `expect visible within(role=region name="From your library") css="a[href^='/notifications#notification-']" has(text="PSY Stage Test Venue {seed.instance} · new shows")`
- `screenshot home-line`

**Transition `arrive-collapse-back-arrive`** (after reaching it; once, first theme, 1440)

1. `click within(role=region name="From your library") css="a[href^='/notifications#notification-']" has(text="PSY Stage Test Venue {seed.instance} · new shows")`
2. `expect url path=/notifications hash~/^#notification-\d+$/`
3. `expect focused css="li[tabindex='-1']"`
4. `expect aria-expanded of within(css="li[tabindex='-1']") role=button name~/^\[Show / = "true"`
5. `expect count of within(css="li[tabindex='-1']") role=link name~/PSY Stage Test Artist {seed.instance}-venue-alert-\d/ >= 6`
6. `screenshot arrival-open`
7. `click within(css="li[tabindex='-1']") role=button name~/^\[Show /`
8. `expect aria-expanded of within(css="li[tabindex='-1']") role=button name~/^\[Show / = "false"`
9. `back`
10. `expect url path=/`
11. `expect visible role=region name="From your library"`
12. `click within(role=region name="From your library") css="a[href^='/notifications#notification-']" has(text="PSY Stage Test Venue {seed.instance} · new shows")`
13. `expect url path=/notifications hash~/^#notification-\d+$/`
14. `expect focused css="li[tabindex='-1']"`
15. `expect aria-expanded of within(css="li[tabindex='-1']") role=button name~/^\[Show / = "true"`
16. `screenshot arrival-again`

**Transition `leave-and-back-keeps-state`** (after reaching it; once, first theme, 390)

1. `click within(role=region name="From your library") css="a[href^='/notifications#notification-']" has(text="PSY Stage Test Venue {seed.instance} · new shows")`
2. `expect aria-expanded of within(css="li[tabindex='-1']") role=button name~/^\[Show / = "true"`
3. `click within(css="li[tabindex='-1']") role=button name~/^\[Show /`
4. `expect aria-expanded of within(css="li[tabindex='-1']") role=button name~/^\[Show / = "false"`
5. `scroll bottom`
6. `saveScroll as inbox`
7. `click within(role=navigation name="Mobile navigation") role=link name~/^Shows/`
8. `expect url path=/shows`
9. `back`
10. `expect url path=/notifications`
11. `expect scroll = saved inbox`
12. `expect aria-expanded of within(css="li[tabindex='-1']") role=button name~/^\[Show / = "false"`
13. `screenshot back-keeps-collapsed`

**Covers** `frontend/app/page.tsx`, `frontend/app/notifications/**`, `frontend/features/home/components/LibraryUpdates.tsx`, `frontend/features/notifications/**`, `frontend/lib/hooks/common/useAuthRouteGuard.ts`, `frontend/lib/hooks/common/useUrlHash.ts`, `backend/internal/api/handlers/notification/**`, `backend/internal/services/contracts/notification*.go`, `backend/internal/services/notification/filter_service.go`, `backend/internal/services/notification/venue_follow_notify.go`, `backend/internal/services/shared/show_display_title.go`

Notes: Needs an alert with more than five shows, so its row has the [Show ...] control. The arrival row is the one the inbox gives tabindex -1. The seeded shows have no title, as real listings do not, so the open list is matched by the act on each line's bill. The first transition runs at 1440; the second at 390, where one alert already makes the inbox taller than the window, so the scroll check has a position to keep (a saved scrollY of 0 fails the check), and it leaves through the phone tab bar.

## search

### The search palette (Cmd+K)

`search.palette` · roles: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /privacy`
2. `press Control+k`
3. `expect visible role=dialog name="Command palette"`

**What is checked** (every role, theme and width)

- `type css="input[placeholder='Search entities or go to page...']"`
- `expect visible role=option name~/^Wake\s+w/ Clay Pigeon/`
- `expect text of role=option name~/^Wake\s+w/ Clay Pigeon/ ~/WFMU$/`
- `expect visible css="[cmdk-group-heading]:text-is(\"Radio\")"`
- `expect visible role=option name~/^The Dusty Show\s+w/ Clay Pigeon\s*Inactive · WFMU$/`
- `scroll role=option name~/^The Dusty Show\s+w/ Clay Pigeon\s*Inactive · WFMU$/`
- `screenshot radio-shows`

**Transition `station-row-opens-the-station`** (after reaching it; once, first theme, 1440)

1. `type css="input[placeholder='Search entities or go to page...']"`
2. `expect visible role=option name~/^WFMU\s*Station · Jersey City, NJ$/`
3. `screenshot station-row`
4. `click role=option name~/^WFMU\s*Station · Jersey City, NJ$/`
5. `expect url path=/radio/wfmu`
6. `expect visible role=heading name="WFMU"`

**Transition `recent-click-enter-and-clear`** (after reaching it; once, first theme, 390)

1. `type css="input[placeholder='Search entities or go to page...']"`
2. `expect visible role=option name~/^Sydney\s*WFMU$/`
3. `click role=option name~/^Sydney\s*WFMU$/`
4. `expect url path=/radio/wfmu/sydney`
5. `expect visible role=heading name="Sydney"`
6. `goto /privacy`
7. `press Control+k`
8. `expect visible role=option name="Sydney"`
9. `screenshot recent-row`
10. `click role=option name="Sydney"`
11. `expect url path=/radio/wfmu/sydney`
12. `expect visible role=heading name="Sydney"`
13. `goto /privacy`
14. `press Control+k`
15. `expect visible role=option name="Sydney"`
16. `press Enter`
17. `expect url path=/radio/wfmu/sydney`
18. `expect visible role=heading name="Sydney"`
19. `goto /privacy`
20. `press Control+k`
21. `expect visible role=option name="Sydney"`
22. `click role=option name="Clear recent searches"`
23. `expect visible role=option name~/^Shows/`
24. `expect absent role=option name="Sydney"`
25. `expect absent role=option name="Clear recent searches"`
26. `screenshot after-clear`
27. `expect visible role=option name~/^Shows/`

**Covers** `frontend/components/layout/CommandPalette.tsx`, `frontend/components/ui/command.tsx`, `frontend/lib/hooks/common/useCommandPalette.ts`, `frontend/lib/hooks/common/useEntitySearch.ts`, `backend/internal/api/handlers/catalog/radio_search.go`, `backend/internal/services/contracts/radio_search.go`

Notes: Stage catalogue data, read 2026-12-19: WFMU's show Wake is hosted by Clay Pigeon and in service; The Dusty Show has the same host and is dormant, so its row reads Inactive; WFMU is a station in Jersey City, NJ; one radio show is named Sydney. A nightly job moves WFMU shows between active and dormant by whether they are on the station's schedule grid, so when the Inactive check fails, read The Dusty Show's lifecycle_state on stage before reporting a defect (the Wake check passes in either state, because an inactive Wake's row still ends in WFMU). Typing clay finds Wake and The Dusty Show by their host alone, which proves both the host search and that the palette keeps such rows. The palette opens with the keyboard shortcut because the top bar's search control differs by width. The second transition picks a show, opens its recent by click and with Enter (the recent is the first row of a just-opened palette, so it is the selected one), then clears the recents. The recent lives in the browser's own storage and each run has its own browser context, so nothing is written to stage and nothing carries over. Each search sends eight requests and the command makes six searches (one in each of the four runs of the checks, one in each transition); anonymous reads are limited to 300 a minute per address, so if stage answers 429 narrow the run with --themes and --viewports. Not opened by this entry: the other users of the shared command primitives in components/ui/command.tsx (the Atlas search, the city filters, the two home city controls), and the radio pages' own data; frontend/features/radio/api.ts is left out of covers because this entry reads one endpoint of the many it lists.

## settings

### Account settings for an unverified address: the Unverified badge and the resend control

`settings.account-unverified` · roles: unverified · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /settings`
2. `expect visible role=heading name="Settings"`
3. `click within(role=region name="Account") role=link name="Manage in profile settings"`

**What is checked** (every role, theme and width)

- `expect url path=/profile`
- `expect visible role=heading name="Edit profile & settings"`
- `expect visible text="Your sign-in email"`
- `expect visible text="Unverified"`
- `expect visible role=button name="Resend verification"`
- `expect absent text="Verified"`
- `screenshot account`

**Covers** `frontend/app/settings/**`, `frontend/features/settings/**`, `frontend/app/profile/**`, `frontend/features/auth/components/settings/**`, `frontend/features/auth/components/verification-resend.tsx`, `frontend/features/auth/hooks/useVerificationResendCooldown.ts`

Notes: Needs the unverified test account on the target: on stage, create it once from backend/ with go run ./cmd/stage-sign-in-link create --role unverified --confirm (the sign-in refusal names that command when it is missing). Runs as that account, which the driver refuses unless the profile reports an unverified address. Never click Resend verification: it sends stage mail to the account. If the address was verified by mistake, restore it with backend/cmd/stage-sign-in-link create --role unverified --confirm. The page shows the account's address; the driver masks it in every screenshot and video.

### Account settings: the sign-in email, from the Settings hub

`settings.account` · roles: user · refused for: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /settings`
2. `expect visible role=heading name="Settings"`
3. `click within(role=region name="Account") role=link name="Manage in profile settings"`

**What is checked** (every role, theme and width)

- `expect url path=/profile`
- `expect visible role=heading name="Edit profile & settings"`
- `expect visible text="Your sign-in email"`
- `expect visible text="Verified"`
- `screenshot account`

**Refused for visitor**

1. `goto /settings`
2. `expect url path=/auth`
3. `expect visible text="Sign in to your account"`

**Covers** `frontend/app/settings/**`, `frontend/features/settings/**`, `frontend/app/profile/**`, `frontend/features/auth/components/settings/**`, `frontend/lib/auth-href.ts`, `frontend/lib/hooks/common/useAuthRouteGuard.ts`

Notes: The page shows the account's address; the driver masks it in every screenshot and video.

### Settings: the Alerts table, its rows, column heads and boxes

`settings.alerts` · roles: user · refused for: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /profile?tab=settings#alerts`

**What is checked** (every role, theme and width)

- `expect visible role=table name="Alert types and the channels each one reaches you on"`
- `expect count of within(css="#alerts") role=columnheader = 3`
- `expect count of within(css="#alerts") role=rowheader >= 6`
- `expect visible role=checkbox name="In-app: An artist or venue you follow announces a show"`
- `expect visible role=checkbox name="Email: An artist or venue you follow announces a show"`
- `expect visible role=checkbox name="Email: Weekly digest for collections you follow"`
- `scroll role=table name="Alert types and the channels each one reaches you on"`
- `screenshot table`
- `scroll role=link name="on each alert"`
- `screenshot last-row`

**Transition `last-row-link-opens-custom-alerts`** (after reaching it; once, first theme, 390)

1. `click role=link name="on each alert"`
2. `expect url path=/settings/notification-filters`
3. `expect visible role=main`

**Refused for visitor**

1. `goto /profile?tab=settings#alerts`
2. `expect url path=/auth`
3. `expect visible text="Sign in to your account"`

**Covers** `frontend/features/auth/components/settings/alert-settings.tsx`, `frontend/features/auth/components/settings/useAnchorScroll.ts`, `frontend/features/auth/hooks/useAlertPreferences.ts`

Notes: At 390 the boxes stand beside the title and the description runs under both at the card's width; at 1440 the text and the boxes are three columns, with the boxes centred on the row. Look at the screenshots for text over text. No box is clicked: a click saves the account's setting.

### Settings: the calendar card, from the Settings hub's Feeds section

`settings.calendar` · roles: user · refused for: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /settings`
2. `expect visible role=region name="Feeds"`
3. `click within(role=region name="Feeds") role=link name="Manage in profile settings"`

**What is checked** (every role, theme and width)

- `expect url path=/profile`
- `scroll text="Your saved shows in the calendar you already use."`
- `expect visible text="Your saved shows in the calendar you already use."`
- `expect visible text="No calendar is checking your saved shows yet."`
- `expect visible within(css="#calendar") role=button name="Add to calendar"`
- `screenshot calendar-card`

**Transition `back-to-hub-and-forward`** (after reaching it; once, first theme, first width)

1. `expect visible text="No calendar is checking your saved shows yet."`
2. `back`
3. `expect url path=/settings`
4. `expect visible role=region name="Feeds"`
5. `forward`
6. `expect url path=/profile`
7. `expect visible text="No calendar is checking your saved shows yet."`
8. `expect visible within(css="#calendar") role=button name="Add to calendar"`
9. `screenshot forward-to-card`

**Transition `anchor-arrive-leave-back-arrive`** (after reaching it; once, first theme, first width)

1. `goto /profile?tab=settings#calendar`
2. `expect focused css="#calendar"`
3. `expect visible text="No calendar is checking your saved shows yet."`
4. `expect visible within(css="#calendar") role=button name="Add to calendar"`
5. `screenshot anchor-arrival`
6. `goto /settings`
7. `expect visible role=region name="Feeds"`
8. `back`
9. `expect url path=/profile hash="#calendar"`
10. `expect visible text="No calendar is checking your saved shows yet."`
11. `expect visible within(css="#calendar") role=button name="Add to calendar"`
12. `goto /profile?tab=settings#calendar`
13. `expect focused css="#calendar"`
14. `expect visible within(css="#calendar") role=button name="Add to calendar"`
15. `screenshot anchor-arrival-again`

**Refused for visitor**

1. `goto /profile?tab=settings#calendar`
2. `expect url path=/auth`
3. `expect visible text="Sign in to your account"`

**Covers** `frontend/features/collections/components/saved-shows-calendar/SettingsCalendar*.tsx`, `frontend/features/collections/components/saved-shows-calendar/settingsCalendarCopy.ts`, `frontend/features/collections/components/saved-shows-calendar/useSettingsCalendar.ts`, `frontend/features/collections/lib/calendarDevice.ts`, `frontend/features/auth/components/settings/**`, `frontend/features/settings/**`, `frontend/app/settings/page.tsx`, `frontend/app/profile/**`, `frontend/lib/auth-href.ts`, `frontend/lib/hooks/common/useAuthRouteGuard.ts`, `frontend/lib/hooks/common/useHydrated.ts`, `frontend/lib/hooks/common/useUrlHash.ts`, `backend/internal/api/handlers/engagement/calendar.go`, `backend/internal/api/handlers/engagement/saved_shows_calendar.go`, `backend/internal/api/routes/calendar.go`

Notes: Checks the card of an account with no calendar link, which is the stage test user's. Never click Add to calendar, New link or Turn off: each writes, and with a link the card shows its addresses, credentials in a screenshot. If the test user ever has a link, this entry fails at the no-calendar line; read the screenshots before publishing anything.

### Settings: the Home page motion card, from the Settings hub's Appearance section

`settings.nameplate-motion` · roles: user · refused for: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /settings`
2. `expect visible role=region name="Appearance"`
3. `click within(role=region name="Appearance") role=link name="Manage in appearance settings"`

**What is checked** (every role, theme and width)

- `expect url path=/settings/appearance`
- `expect visible text="Home page motion"`
- `expect aria-checked of role=switch name="Animate the nameplate" = "true"`
- `expect aria-checked of role=switch name="Show the pause button" = "true"`
- `scroll text="Home page motion"`
- `screenshot both-on`
- `click role=switch name="Animate the nameplate"`
- `expect aria-checked of role=switch name="Animate the nameplate" = "false"`
- `expect visible text="Saved"`
- `screenshot motion-off-saved`
- `goto /settings/appearance`
- `expect aria-checked of role=switch name="Animate the nameplate" = "false"`
- `click role=switch name="Animate the nameplate"`
- `expect aria-checked of role=switch name="Animate the nameplate" = "true"`
- `expect visible text="Saved"`
- `goto /settings/appearance`
- `expect aria-checked of role=switch name="Animate the nameplate" = "true"`
- `click role=switch name="Show the pause button"`
- `expect aria-checked of role=switch name="Show the pause button" = "false"`
- `expect visible text="Saved"`
- `goto /settings/appearance`
- `expect aria-checked of role=switch name="Show the pause button" = "false"`
- `click role=switch name="Show the pause button"`
- `expect aria-checked of role=switch name="Show the pause button" = "true"`
- `expect visible text="Saved"`
- `goto /settings/appearance`
- `expect aria-checked of role=switch name="Show the pause button" = "true"`
- `expect aria-checked of role=switch name="Animate the nameplate" = "true"`

**Refused for visitor**

1. `goto /settings/appearance`
2. `expect url path=/auth`
3. `expect visible text="Sign in to your account"`

**Covers** `frontend/features/settings/components/HomePageMotionCard.tsx`, `frontend/app/settings/appearance/page.tsx`, `frontend/features/home/hooks/useNameplatePreferences.ts`, `frontend/features/home/nameplatePreferences.ts`

Notes: Each switch is turned off and on again, and each change is read back by reloading the page. A switch repaints before its save answers, so a change is not proven until the card shows Saved, which only a save the account accepted can show (it clears on the next change and stays up for 3 s); each reload waits for it. The run leaves the account as it found it, both switches on, and starts by checking that. A run that stops part way can leave the account with motion off or the pause button hidden: the next run then fails its first check here, and home.nameplate-rig fails its first check (it expects Pause animation). To put it right, sign in as the user account on stage, open Settings, Appearance, and turn both Home page motion switches on (or press Play on the home nameplate for motion). A failed save keeps the switch where it was put, with the box Failed to save to your account under the switches; that state needs a blocked request and is covered by unit tests and the PR's screenshots, not here. The reduced-motion line is not emulated here either. The card is last on the page, after Top bar.

## shows

### Party nights, text-only names and a titled concert: in the shows list, on the venue's page, on their own pages

`shows.party-nights` · roles: visitor, user · seed: `party-nights` · widths: 1440, 390

**How to reach it**

1. `goto /shows?cities=Tucson%2CAZ`
2. `expect visible role=article name="PSY Stage Test Show (party-nights {seed.instance}) disco"`

**What is checked** (every role, theme and width)

- `expect text of within(role=article name="PSY Stage Test Show (party-nights {seed.instance}) disco") testId="row-headliner" = "PSY Stage Test Show (party-nights {seed.instance}) disco"`
- `expect visible within(role=article name="PSY Stage Test Show (party-nights {seed.instance}) disco") text="(dance party)"`
- `expect absent within(role=article name="PSY Stage Test Show (party-nights {seed.instance}) disco") testId="row-support"`
- `expect text of within(role=article name="PSY Stage Test Show (party-nights {seed.instance}) dj-night") testId="row-headliner" = "PSY Stage Test Show (party-nights {seed.instance}) dj-night"`
- `expect text of within(role=article name="PSY Stage Test Show (party-nights {seed.instance}) dj-night") testId="row-support" = "w/ PSY Stage Test Act {seed.instance}-party-nights-1 (DJ set)"`
- `expect absent within(role=article name="PSY Stage Test Show (party-nights {seed.instance}) dj-night") role=link name~/PSY Stage Test Act {seed.instance}-party-nights-1/`
- `expect text of within(role=article name="PSY Stage Test Show (party-nights {seed.instance}) concert") testId="row-headliner" = "PSY Stage Test Show (party-nights {seed.instance}) concert"`
- `expect text of within(role=article has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) testId="row-headliner" = "PSY Stage Test Artist {seed.instance}-party-nights-1"`
- `expect text of within(role=article has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) testId="row-support" = "w/ PSY Stage Test Act {seed.instance}-party-nights-2 (comedy), PSY Stage Test Artist {seed.instance}-party-nights-2"`
- `expect visible within(role=article has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) role=link name="PSY Stage Test Artist {seed.instance}-party-nights-2"`
- `expect absent within(role=article has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) role=link name~/PSY Stage Test Act {seed.instance}-party-nights-2/`
- `scroll role=article name="PSY Stage Test Show (party-nights {seed.instance}) dj-night"`
- `screenshot list-party-nights`
- `scroll role=article has(text="PSY Stage Test Act {seed.instance}-party-nights-2")`
- `screenshot list-mixed-bill`
- `goto /venues/{seed.venue_slug}`
- `expect visible within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Show (party-nights {seed.instance}) disco (dance party)")`
- `expect visible within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Show (party-nights {seed.instance}) dj-night")`
- `expect visible within(within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Show (party-nights {seed.instance}) dj-night")) text="PSY Stage Test Act {seed.instance}-party-nights-1"`
- `expect visible within(within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Show (party-nights {seed.instance}) dj-night")) text="(DJ set)"`
- `expect absent within(within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Show (party-nights {seed.instance}) dj-night")) role=link name~/PSY Stage Test Act {seed.instance}-party-nights-1/`
- `expect visible within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Show (party-nights {seed.instance}) concert")`
- `expect visible within(within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) role=link name="PSY Stage Test Artist {seed.instance}-party-nights-1"`
- `expect visible within(within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) role=link name="PSY Stage Test Artist {seed.instance}-party-nights-2"`
- `expect visible within(within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) text="PSY Stage Test Act {seed.instance}-party-nights-2"`
- `expect visible within(within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) text="(comedy)"`
- `expect absent within(within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Act {seed.instance}-party-nights-2")) role=link name~/PSY Stage Test Act {seed.instance}-party-nights-2/`
- `scroll within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Show (party-nights {seed.instance}) disco (dance party)")`
- `screenshot venue-party-nights`
- `scroll within(role=table name="Upcoming shows") role=row has(text="PSY Stage Test Act {seed.instance}-party-nights-2")`
- `screenshot venue-mixed-bill`
- `goto /shows/{seed.disco_slug}`
- `expect visible role=heading name="PSY Stage Test Show (party-nights {seed.instance}) disco (dance party)"`
- `screenshot party-page`
- `goto /shows/{seed.dj_night_slug}`
- `expect visible role=heading name="PSY Stage Test Show (party-nights {seed.instance}) dj-night"`
- `expect visible within(testId="show-header-details") text="PSY Stage Test Act {seed.instance}-party-nights-1"`
- `expect visible within(testId="show-header-details") text="(DJ set)"`
- `expect absent within(testId="show-header-details") role=link name~/PSY Stage Test Act {seed.instance}-party-nights-1/`
- `screenshot dj-night-page`
- `goto /shows/{seed.concert_slug}`
- `expect visible role=heading name="PSY Stage Test Show (party-nights {seed.instance}) concert"`
- `screenshot concert-page`
- `goto /shows/{seed.mixed_slug}`
- `expect visible role=heading name="PSY Stage Test Artist {seed.instance}-party-nights-1"`
- `expect visible within(testId="show-header-details") role=link name="PSY Stage Test Artist {seed.instance}-party-nights-2"`
- `expect visible within(testId="show-header-details") text="PSY Stage Test Act {seed.instance}-party-nights-2"`
- `expect visible within(testId="show-header-details") text="(comedy)"`
- `expect absent within(testId="show-header-details") role=link name~/PSY Stage Test Act {seed.instance}-party-nights-2/`
- `screenshot mixed-page`
- `expect visible within(testId="more-at-venue-rail") text="PSY Stage Test Show (party-nights {seed.instance}) concert"`
- `expect absent within(testId="more-at-venue-rail") text="PSY Stage Test Show (party-nights {seed.instance}) disco"`
- `expect absent within(testId="more-at-venue-rail") text="PSY Stage Test Show (party-nights {seed.instance}) dj-night"`
- `scroll testId="more-at-venue-rail"`
- `screenshot rail-without-party-nights`

**Covers** `frontend/features/shows/billView.ts`, `frontend/features/shows/components/PlainNames.tsx`, `frontend/features/shows/components/DayGroupedShowRow.tsx`, `frontend/features/shows/components/Show{Bill,Header,DiscoveryRails}.tsx`, `frontend/features/shows/showRails.ts`, `frontend/features/venues/components/VenueShowsTable.tsx`, `backend/internal/api/handlers/catalog/{show,venue}.go`, `backend/internal/services/contracts/catalog.go`

Notes: The scenario's four nights fall on the three days after the seeding day, so seed on the day of the run. A row in the shows list is found by its label, which is the show's title, and its printed lead is then compared, so a row that prints TBA fails. The more-at rail lists the room in date order and draws three rows; both party nights are dated before the concert, so while the concert is drawn, a party night the rail did not filter would be drawn too. If the concert itself is missing there, count the venue's other test shows of today and the next two days: three of them fill the rail; or the rail was kept from before the seeding, since the server keeps a room's list for 15 minutes, so run again after that. For the same reason, trust the rail after a deploy only once those minutes are over. The rail checks prove the server's read; the browser's own read is held by ShowDiscoveryRails.test.tsx. The scene page would prove nothing: the test venue is unverified, so no show there is on it.

### A show's page: the header (time and venue line, action rows, history, players)

`shows.show-page` · roles: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /shows/2026-07-28-the-body-at-the-rebel-lounge`

**What is checked** (every role, theme and width)

- `expect visible role=heading name~/^The Body/`
- `expect text of testId="show-lead-line" ~/^\d{1,2}(:\d{2})?(AM|PM) at The Rebel Lounge$/`
- `expect visible testId="venue-location"`
- `expect visible role=group name="THIS SHOW"`
- `expect visible within(role=group name="THIS SHOW") role=button name~/^Sign in to save/`
- `expect visible role=group name="THE VENUE"`
- `expect visible within(role=group name="THE VENUE") role=link name~/^Directions to The Rebel Lounge/`
- `expect visible within(role=navigation name~/^Gig timeline/) text="ON THIS TOUR"`
- `expect text of testId="show-header-details" ~/at The Rebel Lounge[\s\S]*THIS SHOW[\s\S]*THE VENUE[\s\S]*ON THIS TOUR/`
- `expect visible within(testId="show-header-aside") role=heading name="Listen"`
- `expect class of testId="show-header-grid" ~/lg:grid-cols-\[minmax\(0,540px\)_minmax\(0,1fr\)\]/`
- `expect absent testId="show-admin-row"`
- `screenshot tour-and-players`
- `goto /shows/2026-08-03-richard-maxwell-at-the-rebel-lounge`
- `expect visible role=heading name~/^Richard Maxwell/`
- `expect visible role=group name="LAST TIME HERE"`
- `expect count of testId="bill-recurrence-line" >= 1`
- `expect visible within(role=group name="LAST TIME HERE") role=link name~/^More shows in Phoenix/`
- `expect absent text="ON THIS TOUR"`
- `expect absent testId="show-header-aside"`
- `screenshot last-time-here`

**Covers** `frontend/features/shows/components/ShowDetail.tsx`, `frontend/features/shows/components/Show{Header,HeaderGroup,LeadBlock,ActionRows,TicketRow,VenueModule}.tsx`, `frontend/features/shows/components/ShowActions.tsx`, `frontend/features/shows/components/ShowAddToCalendar.tsx`, `frontend/features/shows/components/ShowGigTimeline.tsx`, `frontend/features/shows/components/ShowBillRecurrence.tsx`, `frontend/features/shows/components/ShowListenModule.tsx`, `frontend/features/shows/components/ShowFlyerPlate.tsx`, `frontend/features/shows/components/showHeaderRules.ts`, `frontend/features/shows/components/showTicketLine.ts`, `frontend/features/shows/components/showTimelineCopy.ts`, `frontend/features/shows/components/showStatusStripeCopy.ts`, `frontend/features/shows/showRails.ts`, `frontend/components/shared/AddToCollectionButton.tsx`, `frontend/lib/utils/showTiming.ts`

Notes: Two past catalogue shows at The Rebel Lounge on stage, both verified-venue: The Body (headliner with a previous and a next date, so ON THIS TOUR renders, and two acts with players, so the right column renders; a past show, so the listen heading is the bare Listen) and Richard Maxwell (two acts with a prior Phoenix date, so LAST TIME HERE renders with the scene link closing it; no tour neighbour and no player, so no ON THIS TOUR and no right column). Past shows, so the data does not move with the calendar; a stage database restore could change it. The admin row is not checked here (visitor only). The order check reads the details column's text (lead line, then THIS SHOW, THE VENUE, ON THIS TOUR); the right column check reads the grid's two-column class, which the driver can see at every width, while only the 1440 screenshot shows the column actually beside the details (no step reads layout position). The covers glob keeps the names ShowTicketRow and ShowVenueModule, deleted when this header was rebuilt, so the merge that deleted them counts as covered.

## site

### A missing page

`site.not-found` · roles: visitor, user · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /this-route-does-not-exist expecting 404`

**What is checked** (every role, theme and width)

- `expect visible role=banner`
- `expect visible role=heading name="404"`
- `expect visible text="Page not found"`
- `expect visible role=link name="Go home"`
- `expect visible role=link name="Browse shows"`
- `expect visible role=contentinfo`
- `expect noPageErrors`
- `screenshot missing-route`

**Transition `missing-artist`** (after reaching it; once, first theme, first width)

1. `goto /artists/no-such-artist-stage-check expecting 404`
2. `expect visible role=heading name="404"`
3. `expect visible role=link name="Go home"`

**Transition `missing-venue`** (after reaching it; once, first theme, first width)

1. `goto /venues/no-such-venue-stage-check expecting 404`
2. `expect visible role=heading name="404"`
3. `expect visible role=link name="Go home"`

**Transition `missing-admin-page`** (after reaching it; once, first theme, first width)

1. `goto /admin/no-such-page-stage-check expecting 404`
2. `expect visible role=heading name="404"`
3. `expect noPageErrors`

**Transition `browse-shows`** (after reaching it; once, first theme, first width)

1. `click role=link name="Browse shows"`
2. `expect url path=/shows`
3. `expect visible role=heading name="Upcoming Shows"`
4. `expect absent role=heading name="404"`

**Covers** `frontend/app/global-not-found.tsx`, `frontend/app/not-found.tsx`, `frontend/app/layout.tsx`, `frontend/components/layout/{AppDocument,SiteFrame,NotFoundSlot,PrerenderedPathname}.tsx`

Notes: Vercel serves the prerendered not-found file without running the server, so a part of it that waits for a request leaves the page blank there and nowhere else: no local server shows that fault. The admin path is here because the shell drops its side rail there, so hydrating the shared file at the wrong path throws on it. Run this entry by hand after a change to frontend/proxy.ts or frontend/next.config.ts, which the driver does not count as user-facing.

## venues

### A venue's page reached from a venue alert link marks the alert's shows New

`venues.alert-arrival` · roles: visitor, user · seed: `venue-alert` · widths: 1440, 390

**How to reach it**

1. `goto /venues/{seed.venue_slug}#added-{seed.day}`
2. `expect visible role=heading name="PSY Stage Test Venue {seed.instance}"`

**What is checked** (every role, theme and width)

- `expect visible text="Upcoming shows"`
- `expect visible text~/^\d+ shows? added [A-Z][a-z]{2} \d{1,2} (are|is) marked New\.$/`
- `expect count of text="New" >= 2`
- `scroll text~/added [A-Z][a-z]{2} \d{1,2} (are|is) marked New/`
- `screenshot new-tags`

**Transition `leave-back-arrive-again`** (after reaching it; once, first theme, first width)

1. `expect visible text~/(are|is) marked New\.$/`
2. `click within(role=navigation name="Breadcrumb") role=link name="Venues"`
3. `expect url path=/venues`
4. `expect visible role=heading name~/^Venues/`
5. `back`
6. `expect url path=/venues/{seed.venue_slug} hash="#added-{seed.day}"`
7. `expect visible text~/(are|is) marked New\.$/`
8. `expect count of text="New" >= 2`
9. `screenshot back-keeps-tags`
10. `goto /venues/{seed.venue_slug}#added-{seed.day}`
11. `expect visible text~/(are|is) marked New\.$/`
12. `screenshot arrive-again`

**Transition `no-fragment-no-tags`** (after reaching it; once, first theme, first width)

1. `goto /venues/{seed.venue_slug}`
2. `expect visible role=heading name="PSY Stage Test Venue {seed.instance}"`
3. `expect visible text="Upcoming shows"`
4. `expect visible role=link name~/PSY Stage Test Artist {seed.instance}-venue-alert-1/ nth=0`
5. `expect absent text~/marked New/`
6. `expect count of text="New" = 0`
7. `screenshot no-fragment`

**Covers** `frontend/app/venues/**`, `frontend/features/venues/**`, `frontend/features/shows/components/ShowBill.tsx`, `frontend/lib/hooks/common/useUrlHash.ts`, `frontend/lib/utils/timeUtils.ts`, `backend/internal/api/handlers/catalog/venue.go`, `backend/internal/api/routes/venues.go`, `backend/internal/services/contracts/catalog.go`, `backend/internal/services/notification/venue_follow_notify.go`

Notes: The address an alert email's button and the inbox row's venue link carry (#added-<venue-local day>). Every visitor sees the same marks, so the visitor run is the email reader and the user run the signed-in reader. The page is reached by URL because following the inbox row's link would mark the alert read, a write the check must not make.

### A venue's page

`venues.venue-page` · roles: visitor · seed: none · widths: 1440, 390

**How to reach it**

1. `goto /venues/valley-bar-phoenix-az`

**What is checked** (every role, theme and width)

- `expect visible role=heading name="Valley Bar"`
- `expect visible role=navigation name="Breadcrumb"`
- `expect visible text="Upcoming shows"`
- `expect visible text="Past shows"`
- `expect visible role=button name~/^Follow/`
- `screenshot page`

**Transition `city-directory-map`** (after reaching it; once, first theme, 1440)

1. `goto /venues?cities=Phoenix%2CAZ`
2. `expect visible role=heading name~/^Venues in Phoenix/`
3. `expect visible testId="venue-mini-atlas"`
4. `expect visible within(testId="venue-mini-atlas") role=link name~/in the Atlas/`
5. `screenshot city-directory-map`

**Transition `leave-and-back`** (after reaching it; once, first theme, first width)

1. `click within(role=navigation name="Breadcrumb") role=link name="Venues"`
2. `expect url path=/venues`
3. `expect visible role=heading name~/^Venues/`
4. `back`
5. `expect url path=/venues/valley-bar-phoenix-az`
6. `expect visible role=heading name="Valley Bar"`
7. `forward`
8. `expect url path=/venues`
9. `expect visible role=heading name~/^Venues/`

**Covers** `frontend/app/venues/**`, `frontend/features/venues/**`, `frontend/features/scenes/components/RoomsMapCanvas.tsx`, `frontend/features/scenes/components/roomsMapStyle.ts`, `backend/internal/api/handlers/catalog/venue.go`

Notes: Valley Bar is a catalogue venue on stage with past shows and no upcoming ones; the Upcoming heading shows either way. The city-directory-map transition opens the /venues pane (1280 and up) that draws its rooms through RoomsMapCanvas; a headless run has no WebGL, so the pane may hold the map-unavailable state, which still proves the pane and its boundary.

## Which changes are user-facing

A pull request is user-facing, and gets a stage check after it merges, when it changes at least one path that matches an included glob and no excluded one. Only those paths select entries.

| Included | Why |
| --- | --- |
| `frontend/app/**` | pages, layouts, route handlers and the global stylesheet |
| `frontend/features/**` | feature components, hooks and copy |
| `frontend/components/**` | shared components |
| `frontend/lib/**` | shared hooks, utilities and API clients the pages and features run |
| `backend/internal/api/handlers/**` | request handlers build every response |
| `backend/internal/api/routes/**` | which endpoints exist and who may call them |
| `backend/internal/services/contracts/**` | the response and service types handlers return |
| `backend/internal/services/notification/**` | every alert and digest email (templates, subjects, links) and the inbox rows the notifications API returns |
| `backend/internal/services/auth/email_outbox.go` | account emails (verification, sign-in, calendar steps) |
| `backend/internal/services/shared/show_display_title.go` | the name every show line reads as in the inbox rows and digest emails |

| Excluded | Why |
| --- | --- |
| `**/*.{test,spec}.{ts,tsx,mts,js,mjs}` | tests |
| `**/*_test.go` | tests |
| `**/{__tests__,__mocks__,testhelpers,testdata}/**` | test helpers and data |
| `frontend/lib/**/testing/**` | test helpers |
| `**/{*.testutil,*.fixtures,test-helpers}.{ts,tsx}` | test helpers |
| `**/*Fixtures.{ts,tsx}` | test fixtures |
| `**/{mocks_gen,gen_mocks}.go` | generated mocks |
| `**/*.stories.{ts,tsx}` | stories |

Deliberately not counted:

- `frontend/types/api.d.ts`: generated from the backend's API; the handler and contract paths of the same change already count, and counting it too would list it as uncovered on every such pull request.
- `frontend/{proxy.ts,next.config.ts,content/**,public/**}`: redirects, build config, blog content and static files.
- `backend/internal/services/** (other than contracts, notification, the auth email outbox and the show display title)`: business logic behind the handlers, sweeps and enrichment; too broad to mean "a response changed".
- `backend/{internal/models,db/migrations,cmd}/**`: storage and command-line tools.
- `frontend/{stage-verify,e2e,e2e-hydration,scripts,test}/**, docs, CI, ios/, .claude/`: tooling, tests and documents.
