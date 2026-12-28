# Radio playlists: import past episodes

Written for WFMU. KEXP and NTS use the same backfill route, but what their archives hold isn't described here.

Fills `radio_episodes` and `radio_plays` for a show we already have in `radio_shows`. This goes through the backend's own importer, **not** `ph batch`. For a single playlist from a screenshot, use [screenshot-batch.md](screenshot-batch.md).

There is no dry run: a backfill writes as it goes. Say which show, which dates and which environment, and get a yes before you start one (the shared dry-run rule, applied to a command that has none).

## Before

- The show's `external_id` is its WFMU code (Secret Canine Agents: `C3`), its `archive_url` is `https://wfmu.org/playlists/<CODE>`, and its station's `playlist_source` is `wfmu`.
- Note today's count and what the archive holds:

```bash
curl -s "$API/radio-shows/<slug>" | jq '{id, slug, archive_url, episode_count}'
curl -s -A "Mozilla/5.0" "https://wfmu.org/playlists/<CODE>" | grep -o 'playlists/shows/[0-9]*' | sort -u | wc -l
```

The archive is one page without pagination. The importer (`parseWFMUArchivePage` in `radio_provider_wfmu.go`) leaves out rows without a playlist link and episodes from before 2009, whose pages have another format. It asks WFMU for at most one page a second. An `until` after today counts as today, so pages for coming shows stay out.

## Run it

With an admin token, or in the admin area: Radio, open the show, Backfill Episodes.

```bash
curl -s -X POST "$API/admin/radio-shows/<show_id>/backfill" \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"since":"2011-01-01","until":"2026-07-04"}'          # by air date, both days included; returns a run id
curl -s "$API/admin/radio/sync-runs/<run_id>" -H "Authorization: Bearer $TOKEN"
```

Watch `status`, `episodes_imported`, `plays_imported`, `plays_matched` and `current_episode_date`. `POST /admin/radio/sync-runs/<run_id>/cancel` stops it. Running the same dates again adds nothing twice, but it also doesn't repair old gaps: a playlist that failed to load stays an empty episode, and an episode that aired more than a few days ago isn't fetched again. For scale: 227 episodes with 9,868 plays took about 2 minutes, and 9% of the plays matched an artist we have.

## Check it

The run must end with `success`. `partial` means that some playlists did not load: read the run's errors and report those episodes as missing. The episode count doesn't show it, because an episode without plays counts too.

```bash
curl -s "$API/radio-shows/<slug>" | jq .episode_count                      # against the archive's count
curl -s "$API/radio-shows/<slug>/episodes?limit=25&offset=200" | jq '.total, .episodes[-1].air_date'   # limit is at most 100
curl -s "$API/radio-shows/<slug>/episodes/<date>" | jq '.play_count, .plays[0:3]'
```

## Link the plays to artists

A backfill stores names as the playlist wrote them. A play links to an artist when the name matches one we have at import time. After you add artists, match again; `ph batch --confirm` does it by itself:

```bash
bun run src/entry.ts --env stage radio rematch --show <slug> --dry-run     # from cli/; without --dry-run it writes
```

For a spelling that still doesn't match, add an alias to the artist ([troubleshooting.md](troubleshooting.md#radio-playlist-linking)). DJ talk is imported as plays too (`Music behind DJ: ...`): leave it, and never make an artist of it.

## Shows done

| Show | Slug | WFMU code | Stage show id | Notes |
| --- | --- | --- | --- | --- |
| **Secret Canine Agents** | `secret-canine-agents` | `C3` | 2398 | Host: DJ Perro Caliente, Thu 00:00 to 03:00 ET. Full backfill on stage 2026-07-04: 17 to 227 episodes, from about 2022-07 on. |

The regular station sync brings new episodes by itself. Radio does not use `ph sources`.
