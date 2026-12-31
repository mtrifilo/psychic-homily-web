# Steps and feature entries

The format the driver runs, for `steps --file` and for the entries in `frontend/stage-verify/features/`. The commands are in [SKILL.md](../SKILL.md).

## Steps

Steps are a JSON array. Each object has an `action`; unknown or misspelt keys are errors, never ignored. Every step except `saveScroll` and `wait` takes an optional `timeoutMs` (100 to 60000).

| Action | Fields | Does |
| --- | --- | --- |
| `goto` | `path`, optional `status: 404` | Load a site path (`/x?y#z`) on the target. No `//`, no backslash, no other origin. `status: 404` is for a page whose right answer is 404: the step fails on any other status. |
| `click` | `target` | Click one element (more than one match is an error; narrow it or add `nth`). |
| `type` | `target`, `text` | Fill a field. |
| `press` | `key`, optional `target` | A key such as `Escape`, `Enter`, `ArrowDown`, `Shift+Tab`. |
| `waitForText` | `text` | Wait until the text is visible. |
| `back` / `forward` | | Browser history; fails if the URL does not change. |
| `scroll` | one of `to: top\|bottom`, `y`, `target` | Scroll the window or bring an element into view. |
| `saveScroll` | `as` | Remember `scrollY` under a name. |
| `wait` | `ms` (50 to 10000) | A pause; prefer `expect`, which already waits. |
| `screenshot` | `name` | A viewport screenshot named `<role>-<phase>-<theme>-<width>-<name>.png`. |
| `expect` | `check` + fields below | An assertion, retried until it passes or times out. |

| `check` | Fields | Passes when |
| --- | --- | --- |
| `visible` | `target` | at least one match is visible |
| `absent` | `target` | no match is visible |
| `noPageErrors` | | the page threw no uncaught exception since the run began (console errors do not count) |
| `text` | `target` + one of `equals`, `contains`, `matches` | the single match's text fits |
| `attribute` | `target`, `name` + one of `equals`, `matches`, `missing: true` | the single match's attribute fits |
| `focused` | `target` | the focused element is one of the matches |
| `url` | any of `path`/`pathMatches`, `hash`/`hashMatches` | the current URL fits (`hash` includes `#`) |
| `count` | `target` + `equals`, or `min`/`max` | the number of matches fits |
| `scroll` | `equalsSaved` or `y`, optional `tolerance` (px, default 2) | `scrollY` is within tolerance |

A `target` has exactly one base selector: `role` (with optional `name`, `nameMatches`, `exact`), `text`, `textMatches`, `label`, `testId` or `css`. Add `within` (another target to look inside), `has` (keep matches that contain another target) or `nth` (0 is the first). Prefer role and name; `css` is the escape hatch. Patterns are JavaScript regular expressions and may not match the empty string; text needs at least one visible character.

A `text` check reads the element's rendered text (Playwright's `innerText()`), so CSS counts: a label upper-cased by `text-transform` reads in capitals, and hidden descendants do not count. The facts file's landmark text is read the same way.

A `screenshot` is the viewport as it stands, so one taken right after a `click` shows wherever the click left the page. To show one element, bring it into view first (`{ "action": "scroll", "target": ... }`), then take the screenshot.

Checks come in three kinds. **Positive** checks prove an element you meant is there: `visible`, `text`, `attribute`, `focused`, a `count` that needs a match. **Negative** checks prove something is absent (`absent`, `noPageErrors`, a `count` that allows 0), which a blank page also satisfies. **Neutral** checks (`url`, `scroll`) hold the moment a navigation starts, before anything renders, so they prove no content.

Rules that keep a check from passing on nothing:
- a negative check needs a positive check before it on the same page, that is since the last `goto`, `back`, `forward`, `click`, `press` or `type`;
- a negative check passes only after the absence has held for 1 s (capped at half its timeout): "gone" during a transition is not gone;
- a `scroll` check against a saved value needs the `saveScroll` first, and fails if the page had not scrolled when it was saved (a saved 0 matches any page at the top);
- a positive check on a target that matches nothing fails.

Bring an element into view before asserting on it when it only behaves on screen: animation loops (a canvas, the graph, the globe) stop when offscreen and read as "not moving". Use `{ "action": "scroll", "target": ... }` first.

## Feature entries

The feature map is data the driver runs: one file per feature in `frontend/stage-verify/features/<name>.json`. `validate` checks every file; the unit tests run it too.

| Field | Meaning |
| --- | --- |
| `name` | Stable id, `<area>.<feature>`, lower case (`notifications.venue-alert`). The file is `<name>.json`. |
| `title` | What a person would call the feature. |
| `roles` | Who sees it. Reach + checks run as each, in every theme and width. |
| `seed` | The seed scenario it needs on the target (`"venue-alert"`, `"saved-shows"`, `"party-nights"`), or `null`. `entry` does not seed; it prints `needs seed scenario ...` and records `needsSeed` in the facts (`post-merge` seeds by itself). Scenarios are written by `backend/cmd/stage-seed` ([seeding.md](seeding.md)). Any string of the steps may name a value of the scenario's result line as `{seed.<key>}` (`venue-alert`: `instance`, `venue_id`, `venue_slug`, `day`, `listed`; `saved-shows`: `instance`, `venue_id`, `venue_slug`, `saved`, `other_saves`; `party-nights`: `instance`, `venue_id`, `venue_slug`, `disco_slug`, `dj_night_slug`, `concert_slug`, `mixed_slug`), so the entry follows whichever instance and day were seeded; such an entry runs only with `--seed-result "<the confirmed result line>"` and refuses without it. |
| `covers` | Repository paths whose change this entry checks, as globs (`frontend/features/venues/**`; `**` spans folders, `*` stays in one, `{a,b}` is a choice), each under `frontend/` or `backend/`. `affected` and `post-merge` run the entry when a user-facing path it covers changes. A unit test fails when a glob matches no file. |
| `viewports` | Optional: the widths the feature exists at, when not both (`[1440]` for the bell, which a phone does not show). |
| `reach` | How a user gets there, as steps; starts with a `goto`. Click through the product where you can instead of jumping to a URL. |
| `checks` | What must be true once there; at least one positive `expect`. |
| `transitions` | Optional `[{ "name", "viewport"?, "steps" }]`: navigation to exercise (arrive, leave, Back, arrive again). Each runs after `reach` in a fresh page, once, in the first theme, at its `viewport` (1440 or 390) if it names one, else the first width. Name the width when the steps use chrome shown only there (the desktop Primary navigation, the phone tab bar). |
| `refusedFor` | Optional `[{ "roles", "viewport"?, "steps" }]`: roles that must not get the feature and the steps that prove it (a visitor is sent to `/auth`; a user is told no). Each group starts with a `goto`. |
| `notes` | Free text for the next person. |

Reach + checks, each transition and each refusal group must end with a positive check after their last `goto`, `back`, `forward`, `click`, `press` or `type`, so the page they end on is proven, not just its URL.

Example (`admin.console.json`, abridged):

```json
{
  "name": "admin.console",
  "title": "Admin console",
  "roles": ["admin"],
  "seed": null,
  "reach": [{ "action": "goto", "path": "/admin" }],
  "checks": [
    { "action": "expect", "check": "visible", "target": { "role": "heading", "name": "Admin Console", "exact": true } },
    { "action": "screenshot", "name": "console" }
  ],
  "refusedFor": [
    {
      "roles": ["user"],
      "steps": [
        { "action": "goto", "path": "/admin" },
        { "action": "expect", "check": "url", "path": "/", "timeoutMs": 15000 },
        { "action": "expect", "check": "visible", "target": { "role": "main" } },
        { "action": "expect", "check": "absent", "target": { "role": "heading", "name": "Admin Console", "exact": true } }
      ]
    }
  ]
}
```

`notifications.venue-alert.json` shows transitions (one at 1440, one at 390), `focused`, `attribute`, `saveScroll`, a scroll check and `{seed.instance}` on the home-line-to-inbox flow; it runs with the `venue-alert` result line.

To write an entry: open the page with `shoot` first and read `landmarks` and the screenshot to choose targets; write the file with its `covers`; `validate`; run it with `entry`; read every screenshot; run `map` and commit the page with the entry. An entry must fail when its feature breaks: name the breakage it catches in the PR. An entry never clicks a control that writes (a save, mark read, a link inside an inbox row, which marks it read, or anything that makes a calendar link); reach the state through the seed instead.

`map` writes [feature-map.md](../feature-map.md), the readable list of all entries. Never edit that page by hand: a unit test and `map --check` fail while it differs from the entries.

## Which entries a change calls for

`affected` takes repository-relative changed paths, or `--range A..B` (every path any commit in the range touched; a rename counts as its old and its new path, a deletion counts), and prints the entries to run with the paths each covers, then every user-facing changed path no entry covers, then how many paths are not user-facing. Only user-facing paths select entries, so a change to tests alone runs nothing; a path two entries cover runs both.

A path is user-facing when it matches `frontend/app/**`, `frontend/features/**`, `frontend/components/**`, `frontend/lib/**` (shared hooks, utilities and API clients), `backend/internal/api/handlers/**`, `backend/internal/api/routes/**`, `backend/internal/services/contracts/**`, `backend/internal/services/notification/**` (every alert and digest email, and the inbox rows the API returns) or `backend/internal/services/auth/email_outbox.go`, and is not a test, test helper or fixture, test data, generated mock or story. The rule is `USER_FACING` in `frontend/stage-verify/coverage.ts`; the feature map page prints it with what is deliberately left out. An entry covers a `frontend/lib` module only when one of its checks asserts something that module produces (a fragment arrival, the sign-in gate opening or refusing, a date or line of copy the check counts or reads), not merely because a page the entry visits imports it. App-wide plumbing such as the API client, the query client and the auth context is therefore covered by no entry, and most of `frontend/lib` reports as uncovered (PARTIAL after merge) until someone checks it by hand or an entry is written for it.

An uncovered user-facing path means nobody has written down how a user reaches what it changed: check it by hand with `shoot` or `steps`, and add an entry (or a `covers` glob) in the same or a follow-up PR.
