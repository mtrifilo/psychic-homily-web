# Label release-pass (Bandcamp discography → releases)

After roster ingest + Bandcamp links, pull each artist's Bandcamp discography into `release` entities — title, year, type, playable Bandcamp link, genre/locale tags.

**Why this matters for embeds:** each release's Bandcamp `/album` or `/track` URL (written as `external_links: [{ platform: "bandcamp", url: "…" }]`) is what powers the **artist** playable embed. On create / add-link, the backend **fills** `artists.bandcamp_embed_url` when empty (`release_derived`, fill-when-empty — first qualifying link wins; later releases do not overwrite an already-set embed). Auto-derived embeds are recomputed only when a release or its Bandcamp link is removed (so a deleted featured release does not leave a stale URL). A roster that only stores profile roots (`https://<artist>.bandcamp.com`) leaves artists without a reliable player until this pass (or the slower profile→embed resolver) runs. Capture `/album|/track` URLs here — not just roots.

**Prerequisites:** artists exist; Bandcamp roots on artists ([link-enrichment.md](link-enrichment.md) if needed).

**Proven:** 12XU (133), Feel It (407), Dais (927 / 501 new, 2026-07-03).

Adding tags with a `phk_` token skips the tag rate limit. **Running a release batch again** normally skips what we have. A stored release is a match only when its title is the same or similar **and** it credits one of the item's artists ([the rule](../../../../cli/README.md#release-matching)). Read the dry run for:

- **A SKIP or UPDATE with a similar title.** It may be another release by the same artist ("Demo", "Demo II"). The line shows the artists of both sides. **A SKIP still writes:** its tags go onto the matched release, and so do a label that has a `source_url` and its catalog number; the release's artists are linked to that label. Take a wrong match out of the batch before `--confirm`.
- **A CREATE of something we hold.** The search needs the title spelled as we store it: "Suffer EP" does not find "Suffer", and "Cafe" does not find "Café". Take it out of the batch.
- **A CREATE that says "Left alone".** The named release has the title but another artist, or one who is not certain. Nothing goes onto it. If the two artists are one act under two names, take the item out and give it to the owner.
- **"will not be created", with "it is not certain that".** The artist name matched only in part, one side is a joint name ("A & B"), or each side names an artist the other lacks. Nothing is written for the item. If it is the same release, use the stored artist names in the batch. If not, take it out and add it by hand.
- **"will not be created", with "it fits several stored releases".** State the `release_year` and `release_type` of the one you mean. If they do not settle it, we may hold the release twice: take the item out and give it to the owner.
- **"Is this the same release?".** The title and artist match, but the year or type differs. It may be a reissue, or another release with the same title. If it is another one, take it out.

## Per-artist extraction

1. **Discography = `#music-grid` ONLY.** Fetch `<artist>/music`. Parse `<ol id="music-grid">` `/album/` + `/track/` hrefs. **Do NOT regex whole page** — `*label` redirects explode tracklists into fake singles. No grid → single album from redirect/`og:url`.
2. **Fields from JSON-LD** `MusicAlbum`/`MusicRecording`: name, `byArtist` (credited artist), `datePublished` year, `numTracks`, `keywords`.
3. **`release_type`:** `/track` or ≤2 tracks → `single`; 3–6 → `ep`; 7+ → `lp`.
4. **Artist name must match stage entity exactly** — patch roster display vs stage form on `Unresolved artists:`.
5. **Band name and place, as the page shows them** — both are in the page's sidebar. The band check needs them.

## Band check (required before the dry run)

A stored Bandcamp address can belong to another band with the same name, and importing from it puts that band's releases, tags and player on our artist. Save the extracted pages as one JSON array, one entry per artist:

```json
[
  {
    "artist_id": 2414,
    "artist_name": "Spahn Ranch",
    "page_url": "https://spahnranch.bandcamp.com",
    "page_name": "Spahn Ranch",
    "page_location": "Detroit, Michigan",
    "releases": [
      { "title": "Back to the Wood", "url": "https://spahnranch.bandcamp.com/album/back-to-the-wood", "artist": "Spahn Ranch" }
    ]
  }
]
```

- `artist_name` is our name for the artist, `page_name` the page's. `page_url` is the address the page was finally served from, after any redirect.
- `page_location` is the place exactly as shown ("City, Region"), or `null` when the page shows none. Do not fill it from anywhere else.
- Every release needs `url`, its full address, and `artist`, the credited artist. The addresses let the check tell which of our releases came from this page. The command refuses a release without `url`; it does not read `artist`.
- Any other field (year, type, keywords) is allowed and is kept in the output.

```bash
bun run src/entry.ts --env <env> bandcamp check /tmp/releases-raw.json --out /tmp/releases-confirmed.json
```

The command only reads our API and never requests Bandcamp. A page passes when a title on it equals a title we hold from another source, or when its city is the artist's home city. Generic titles (demo, live, EP, a bare number), self-titled releases, and a state or country alone confirm nothing. The same city name in a state or country that contradicts ours is a different city; when we hold no state or country, the city name is enough and the report says "we hold no state or country". Everything else is **held**.

- **A confirmed page with "note: the page is named …"** may be a label's page. The output keeps every release on it, so build the batch and the tags only from releases whose `artist` is our artist.
- **Build the batch from `/tmp/releases-confirmed.json` only.** Write no releases, tags or links for a held artist.
- **Give the owner the held list** as printed: it carries both sides' name, place and titles. After an explicit yes for an artist, rerun with `--allow <artist-id>[,<artist-id>…]`. Never allow an artist on your own judgment.
- Exit code 1 means some artists could not be checked. They are not in the output; fix the cause and rerun.
- A city we hold may itself have been copied from the same Bandcamp page, and the command cannot see that. The report prints both sides' titles for a page confirmed by city alone: compare them, and if they do not fit the artist, treat the artist as held.
- "no link to show its source" on a title match means our release may have come from anywhere, this page included. Look at that release before importing.

## Labels: leave them out

Bandcamp does not say which label an album is on. An artist on a label's roster has albums on other labels and albums on none, so the roster is no evidence for any one album. **Do not write `labels` or `catalog_number` in a release-pass batch.** The artist's link to the label comes from the roster ingest.

The one exception is an album that another source names for that label, such as the label's own catalogue page. Read that source for each album, and give its address: `"labels": [{"name": "Dais Records", "source_url": "https://..."}]`. The artist's Bandcamp page, a roster page and the label's home page are not such a source.

A release we already have gets a label and its `catalog_number` only with that address; without it both are left off, the dry run and the result say so, and the rest of the item goes ahead. The program does not open the address, so it cannot tell a page you read from one you assumed. When items do carry labels with an address, the dry run ends with **"Labels to add to releases we already have"**: one line for each label a stored release would get, with the labels it has now and the address. Check each line against its page, and take out every label you cannot support. A label of a new release is not in that list: it is on the `Labels` line of the CREATE.

## Tags

Allowlist + promotion loop — see [tag-allowlist.md](tag-allowlist.md).

## Workflow

1. Re-derive Bandcamp roots (roster list omits `bandcamp`) — re-parse hub or read artist detail
2. **Sample 3–5 artists first** (single-release `*label` page + own-domain)
3. Extract all → cache raw pages (with band name and place) + dropped-keyword report. **≥600ms between requests**, retry empty grids, **resume file** for interrupted runs
4. **Band check** (above) → held list to the owner; everything below uses the confirmed pages only
5. Promote tags, build the batch from the confirmed pages, without `labels` ([why](#labels-leave-them-out))
6. Dry-run → fix unresolved → 0 unresolved
7. Confirm
8. Verify tags via `GET /entities/release/{id}/tags`; verify Bandcamp links + artist embeds via the checklist below (artist releases *list* omits `external_links`)
9. **Embed verification** (below) — sample artists until embeds look right
10. Optional: [artist-tag-rollup.md](artist-tag-rollup.md)

## Embed verification (after roster + release-pass)

Leave out artists the band check held: having no release links and no embed is correct for them, not a sign the pass is still needed.

Lightweight checklist so a newly ingested label roster is confirmed to feed the playable-embed pipeline. Run steps 2–4 only after release-pass (or after you knowingly skipped it and accept no-player). List/roster projections omit `social`, `bandcamp`, `bandcamp_embed_url`, and release `external_links` — **always use detail endpoints**.

1. **Roster landed roots where the source had them** (post-roster / post-link-enrichment) — for a sample of artists: `GET /artists/{id}` → `social.bandcamp` is a profile root (`https://<slug>.bandcamp.com`) when the roster/hub exposed one. Names-only Shopify rosters (Sacred Bones, Dais) need [link-enrichment](link-enrichment.md) first.
2. **Release-pass wrote playable links** — discover release IDs via `GET /artists/{id}/releases`, then for each sampled ID: `GET /releases/{id}` → `external_links` includes an embeddable `/album/` or `/track/` URL (release-pass writes these as `platform: "bandcamp"`; the embed gate is URL shape, not the platform label). Prefer confirming at least one such release per sampled artist that has a Bandcamp discography.
3. **Artist embed filled** — same `GET /artists/{id}` → `bandcamp_embed_url` is a non-null `/album` or `/track` URL (any valid release link is fine — **first fill wins**, not necessarily the newest). Empty embed + present embeddable release link ⇒ check URL path is `/album|/track`, confirm the artist is credited on that release; if the links are older than that automatic fill, add the link once through the release links endpoint, or fill many with `go run ./cmd/backfill-artist-bandcamp-embeds` from `backend/` with `--env <file>` for the environment you mean (without it, it reads the local database; check the `Target:` line). Dry run first, then `--confirm` after the owner's yes) — do **not** recreate releases. Empty embed + no embeddable release links ⇒ release-pass still needed (profile resolver may fill asynchronously from the root; treat that as a fallback, not the primary path).
4. **Coverage sanity** — spot-check ~5–10 roster artists (mix of single-release and deep discographies). If many have roots but zero embeds and zero release Bandcamp links, the release-pass did not run or skipped that artist.

Do **not** treat label/venue Bandcamp fields as embed sources — artist embeds only.
