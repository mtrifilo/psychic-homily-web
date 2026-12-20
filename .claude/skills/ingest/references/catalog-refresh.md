# Stale-first catalog refresh

Once sources are registered (PSY-1149), refresh the **stalest first** instead of by hand.

## Invoking

> `/ingest <env> — refresh the N stalest registered sources`

Agent runs: `ph sources stale --limit N` → matching ingest per row → `ph sources refresh` to stamp. Pause for OK at each dry-run.

## The loop

```bash
cd /Users/mtrifilo/dev/psychic-homily-web/cli
bun run src/entry.ts --env <env> sources stale --limit 20 --max-failures 5
```

For each row (`TYPE ID LAST-REFRESHED FAILS KIND SOURCE-URL LAST-FAILURE`):

1. **Run matching workflow** using `SOURCE URL`. When `KIND` is set, read the stored recipe first (`sources show <venue|label> <id>`) and fetch the way it says instead of working it out again:
   - `TYPE=venue` → [venue-events.md](venue-events.md)
   - `TYPE=label` → [label-roster.md](label-roster.md)
   Dry-run + QA scans, OK, `--confirm` (idempotent).
2. **Stamp refresh:**
   ```bash
   bun run src/entry.ts --env <env> sources refresh <venue|label> <id>
   # on failure (raises FAILS, stores the reason; a later refresh clears both):
   bun run src/entry.ts --env <env> sources fail <venue|label> <id> --reason "<why>"
   ```

## Seeding the registry

```bash
bun run src/entry.ts --env <env> search venue "Empty Bottle"
bun run src/entry.ts --env <env> sources register venue <id> "https://www.emptybottle.com/"
bun run src/entry.ts --env <env> sources register label <id> "https://www.sacredbonesrecords.com/pages/artists"
```

Seed from venue registry ([venue-events.md](venue-events.md)) and label registry ([label-roster.md](label-roster.md)). Register is idempotent (upsert).

**Multi-room orgs:** one calendar URL → register **one row per venue entity** that gets shows; stamp each after refresh.

Stage seed (2026-06-21): First Avenue/94, Empty Bottle/14, Thalia Hall/107, Club Congress/109, Schubas/110, Lincoln Hall/111, Sleeping Village/112, Metro Baltimore/113, Zebulon/43, Sacred Bones label/1.

## Fetch recipes

When the real fetch differs from the public URL, store it on the row so the next refresh starts from it:

```bash
cfg=$(mktemp -t ph-recipe.XXXXXX)   # one file per run: parallel agents must not share it
# write the recipe JSON to "$cfg", then:
bun run src/entry.ts --env <env> sources recipe venue <id> --kind <kind> --config-file "$cfg"
bun run src/entry.ts --env <env> sources show venue <id>   # check fetch_config before relying on it
```

`--kind` is lower case (`a-z0-9_-`); no list of known kinds is kept yet, so name it for how the fetch works. `--config-file` is required: one JSON object, at most 16 KiB (`{}` when the kind needs no settings), numbers written plainly (`1000`, not `1e3`). It may hold a key the venue's public page hands to every browser; never a private credential. Setting a recipe replaces the whole recipe and stamps it as checked. Re-registering a source keeps its recipe.
