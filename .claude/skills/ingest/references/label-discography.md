# Label discography-page ingest

Flat **catalogue list** pages (often defunct labels) → label + artists + releases directly (no Bandcamp). Proven: **Creation Records** (`creation-records.com/discography/`, 104 artists + 325 singles, 2026-06-22).

## Parser

- **Format:** `CAT – Artist – Title` per line, `<br>`-separated (`CRE001 – The Legend! – '73 in '83`). Split on ` – ` (en-dash).
- **Parse BODY, NOT `<head>` JSON-LD/meta** — SEO plugins embed truncated run-together copy.
- **Exclude placeholders** — `CRE### – Not used`, trailing "THE END".

## Fields

- **`release_type`:** page framing (Creation `CRE` = singles → default `single`). Re-type `\bEP\b` titles → `ep` via `PUT /releases/{id}`.
- **`catalog_number`:** set `"labels": [{"name": "<label>", "source_url": "<address>"}]` + `"catalog_number": "<CAT>"` on **every** row. `<address>` is the page the row was read from: the catalogue page, the page of the list when it has several, or the release's own page on the label's site. The script that parses the page writes it. Without it, a release we already have gets neither the label nor the number. Single-label only. A self-release has no label: leave `labels` out, never the band's own name.
  - **Written only when the release is first linked to the label.** A release that is linked already keeps what it has, an empty number too, and the dry run lists yours under "Left off releases we already have". To fill or correct it: `"overwrite_catalog_number": true` on the item in a batch, or `--overwrite-catalog` on `submit release` (a batch has no such flag). The label needs its `source_url` for this too.
- **No year** when page omits it.
- **Label metadata** from known history (flag as such). Don't set `website` to fan-archive URL.
- **Collaborations kept whole.** Same person different credit → keep both; flag for merge.

## Workflow

1. Parse → unique artists + releases; label with inline `artists` + one `release` per row
2. **Artist-skip QA CRITICAL** — famous-label collisions at 0.6 fuzzy. Pre-create via `POST /admin/artists`
3. Dry-run → confirm → verify roster `count` + sample `GET /artists/{id}/releases`
4. **Don't register defunct labels** for refresh (frozen catalog)

**Running a release batch again** normally skips what we have. A stored release is a match only when its title is the same or similar **and** it credits one of the item's artists ([the rule](../../../../cli/README.md#release-matching)). Read the dry run for:

- **A SKIP or UPDATE with a similar title.** It may be another release by the same artist ("Demo", "Demo II"). The line shows the artists of both sides. **A SKIP still writes:** its tags go onto the matched release, and so do a label that has a `source_url` and its catalog number; the release's artists are linked to that label. Take a wrong match out of the batch before `--confirm`.
- **A CREATE of something we hold.** The search needs the title spelled as we store it: "Suffer EP" does not find "Suffer", and "Cafe" does not find "Café". Take it out of the batch.
- **A CREATE that says "Left alone".** The named release has the title but another artist, or one who is not certain. Nothing goes onto it. If the two artists are one act under two names, take the item out and give it to the owner.
- **"will not be created", with "it is not certain that".** The artist name matched only in part, one side is a joint name ("A & B"), or each side names an artist the other lacks. Nothing is written for the item. If it is the same release, use the stored artist names in the batch. If not, take it out and add it by hand.
- **"will not be created", with "it fits several stored releases".** State the `release_year` and `release_type` of the one you mean. If they do not settle it, we may hold the release twice: take the item out and give it to the owner.
- **"Is this the same release?".** The title and artist match, but the year or type differs. It may be a reissue, or another release with the same title. If it is another one, take it out.

The dry run ends with "Labels to add to releases we already have". Compare that list with the catalogue page before `--confirm`. A second list, "Left off releases we already have", names each label and number that is not written, with the reason. "It has no source_url" means that the script did not write the address: fix it and run it again.

## Label registry (discography pages)

| Label | Discography URL | Render | Notes |
| --- | --- | --- | --- |
| **Creation Records** | `https://creation-records.com/discography/` (fan archive) | Server-rendered (WordPress) — plain `curl`; the list is a `<br>`-separated `<p>` (parse the BODY, not the truncated `<head>` meta copy) | First run 2026-06-22 → **stage**: label id 4 (London, UK — from known history) + **104 artists + 325 singles**. The `CRE` catalogue = singles (albums are `CRELP`, not on this page). 8 "Not used" placeholders excluded; 18 EP-titled re-typed `single`→`ep`. Pre-created BMX Bandits / Momus / Phil Wilson / Silverfish / William to beat 0.6 fuzzy false-matches. Ed Ball/Edward Ball kept as 2 (same person, source credits both). No year. Catalogue numbers were not part of the first run; to add them, run the batch again with `"overwrite_catalog_number": true` and the label's `source_url` on each item. Not registered for refresh (defunct = frozen). |
