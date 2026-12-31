# Seed data on stage

`backend/cmd/stage-seed` writes named, repeatable scenarios to stage for the test accounts. Run it from `backend/` in a checkout that contains it (main), with the Railway CLI available. Without `--confirm`, every run is a dry run: it prints the plan and writes nothing.

```bash
# Put a venue alert on stage for the test user (11 upcoming shows; add flags as needed)
go run ./cmd/stage-seed venue-alert                                   # dry run: prints the plan
go run ./cmd/stage-seed venue-alert --confirm
go run ./cmd/stage-seed venue-alert --cancelled --moved --past --confirm
go run ./cmd/stage-seed venue-alert --over-cap --confirm             # 101 shows, one over the row's list cap
go run ./cmd/stage-seed venue-alert --day 2026-12-10 --shows 4 --confirm   # day: today or up to 13 days back

# Saved shows for the library and the calendar panel
go run ./cmd/stage-seed saved-shows --confirm                         # 5 shows, one a week from today+3
go run ./cmd/stage-seed saved-shows --count 8 --from 2026-12-20 --confirm  # from: today to 60 days ahead

# Party nights, text-only names and a titled concert at the test venue (4 shows, today+1 to today+3)
go run ./cmd/stage-seed party-nights --confirm

# Your own independent set (leaves instance a alone), then remove it
go run ./cmd/stage-seed venue-alert --instance b --confirm
go run ./cmd/stage-seed clean --instance b --confirm
```

- **Naming a scenario.** An entry names a scenario by its command name, `"seed": "venue-alert"`, `"seed": "saved-shows"` or `"seed": "party-nights"`. The default instance is `a`, the standing one. The driver knows the scenarios and their result keys from `SEED_KEYS` in `frontend/stage-verify/seedValues.ts`; a new stage-seed scenario, or a renamed result key, must be added there too, and `validate` rejects any other seed name (`post-merge` passes it to stage-seed with `--confirm`).
- **The result line.** Each run ends with one line to read instead of prose; pass the confirmed one to `entry --seed-result`:
  ```
  result scenario=venue-alert instance=a dry_run=false venue_id=168 venue_slug=psy-stage-test-venue-a-tucson-az day=2026-12-12 listed=1519,1506,...
  result scenario=saved-shows instance=a dry_run=false venue_id=168 venue_slug=... saved=1520,... other_saves=0
  result scenario=party-nights instance=a dry_run=false venue_id=168 venue_slug=... disco_slug=psy-stage-test-a-party-nights-disco dj_night_slug=... concert_slug=... mixed_slug=...
  ```
- **Re-running.** Re-running a scenario puts it back exactly: drifted rows are restored, and the alert is unread again. Running it with different flags (or on another day, since `--day` defaults to today) converges to the new state.
- **Where to look.** Sign in as the test user. The alert is in the bell and on `/notifications`. The venue page is `/venues/<venue_slug>`, and with the alert-day fragment `/venues/<venue_slug>#added-<day>`. The test venue and artists are unverified and named `PSY Stage Test ...`. The `venue-alert` scenario's upcoming shows have no title, as real listings do not, so each reads as the test artist on its bill; find a seeded show by `data_source = 'stage_seed'`, never by its title. The `party-nights` scenario's nights are a party night that names nobody (kind "dance party"), a party night with a text-only DJ (kind "DJ set"), a titled concert with no artist, and an untitled bill of two test artists with a text-only act (kind "comedy") between them; it dates them from the day it runs, so run it again before you look on a later day. The rows appear in stage's show lists for Tucson, and never in the venue directory or on scene pages. Every instance's rows belong to the same test user, so the inbox and the library show all seeded instances at once; entries pick their own by `{seed.instance}`.
- **When clean refuses.** `clean` refuses and deletes nothing if anything it did not create points at its rows, for example a follow added by hand as another account; the message names the table, so remove that row first. A text-only name added to a test show by hand counts too, and so does a vote or an editor's word on the link between the two artists of the `party-nights` bill (remove the row in the named table, not the link); the link itself and the community label made from it, which stage's nightly jobs derive, go with the clean. Do not clean while those jobs run: a link they are about to write to a deleted artist fails their whole run until the next one. A clean can also roll back if a row naming a test row was written while it ran; run it again. `venue-alert` owns all alert state of its instance's main venue, so another scenario must not write the batch or alerts there.
- **Before a stage-to-production database restore**, every seeded row must be gone (a restore would copy them to production, where `stage-seed` cannot reach): `go run ./cmd/stage-seed clean --all` (dry run) must print `clean: no tool rows in scope`. The stored whole map (`graph_overview_snapshots`) is no tool row: once a nightly run has seen the `party-nights` bill, it names those two artists until a run after the clean builds it again, so restore only after that. The full gate belongs to `psy-deploy-prod`'s restore section.
