# Psychic Homily

Psychic Homily is a music discovery platform focused on live music. Discover who's playing in more than 200 cities, learn about the artists and openers, and find similar artists.

You can also explore a map of venues, live radio playlists, a graph of how artists are connected, and more!

### [Visit psychichomily.com](https://psychichomily.com)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/images/city-dark.png">
  <img src=".github/images/city-light.png" alt="The Los Angeles page, with shows listed by day: start time, artists, venue, and the price when it is known">
</picture>

It's free, and you do not need an account to look around. You can:

- **[Pick a city](https://psychichomily.com/scenes)** and see who is playing tonight, this weekend or in the next four weeks. Most are in the United States, such as Chicago, Los Angeles, New York and Seattle.
- **Open an artist** to see their shows, records and record labels, with links to listen.
- **[Read radio playlists](https://psychichomily.com/radio)** to see what DJs have played at the stations WFMU, KEXP and NTS.
- **[Look at a map](https://psychichomily.com/atlas)** to find cities and venues.

## Make it yours with a free account

- **Build your own show list.** Save the shows you want to see, and add them to your calendar app if you like.
- **Follow artists** to hear about their new shows, nearby or anywhere, and get a weekly roundup of their new releases.
- **Follow venues** to know when they add shows.
- **Get label alerts** when an artist on a favorite label books a show.

Alerts appear on the site. Show alerts can come by email too, but only if you turn that on.

## What makes it different

The pages are linked, so one show can lead you to music you did not know. Go from a show to its opening band, from the band to its record label, and from the label to shows by its other bands.

Artist pages also suggest similar artists and say why: they played the same show, are on the same label, have a member in common, or were played on the same radio show.

## Help without coding

You know things about your local scene that we do not. With a free account you can:

- [Add a show](https://psychichomily.com/shows/submit) that is missing.
- Correct a page, or add a link to an artist's music. Edits from new accounts are checked before they appear.
- [See what is missing](https://psychichomily.com/contribute) and fill a gap.

Found a mistake, or have a question? Use the Contact link at the bottom of most pages.

## Where the information comes from

- **Shows** come from venue calendars, festival lineups and people who add them. The list is not complete, and plans change, so check with the venue before you go.
- **Radio plays** come from the playlists that stations publish. New ones are added automatically.
- **Artist and record details** come partly from public databases such as [MusicBrainz](https://musicbrainz.org), a music encyclopedia that anyone can edit. Some artist photos come from [Wikimedia Commons](https://commons.wikimedia.org).

Psychic Homily does not host music. Players and links lead to services such as Bandcamp and Spotify.

---

## For developers

Everything below is for people who want to run or change the code.

### How it is built

| Folder | What it is |
| --- | --- |
| `frontend/` | The website: Next.js, React, TypeScript, Tailwind CSS |
| `backend/` | The API: Go, with a PostgreSQL 18 database |
| `cli/` | `ph`, a command-line tool for adding and correcting data |

### Run it on your computer

You need [Go](https://go.dev/) 1.27.5 or newer, a recent [Bun](https://bun.sh/) and [Docker](https://www.docker.com/). Ports 3000, 5432 and 8080 must be free. You do not need any API keys to browse the sample data.

**1. Set up the database.** The example settings work as they are. Docker Compose needs both files, so keep them the same.

```bash
git clone https://github.com/mtrifilo/psychic-homily-web.git
cd psychic-homily-web/backend
cp .env.example .env
cp .env.example .env.development
docker compose run --rm migrate   # starts PostgreSQL and creates the tables
go run ./cmd/seed                 # adds sample data
```

**2. Start the API.** Stay in `backend/`, and leave this running:

```bash
go run ./cmd/server
```

It is ready when [localhost:8080/health](http://localhost:8080/health) answers. The API also starts background jobs, and some fetch public data from other sites. To keep the radio job off, use `DISABLE_RADIO_FETCH=1 go run ./cmd/server`.

**3. Start the website.** In a second terminal, from the top folder of the project (`psychic-homily-web`):

```bash
cd frontend
bun install
bun run dev
```

Open [localhost:3000](http://localhost:3000). To sign in, use `testuser@test.local` with the password `testuser123`. The sample data also has an admin: `admin@test.local`, `admin123`.

Press Ctrl+C to stop the API and the website. Run `docker compose down` in `backend/` to stop the database; your data is kept. To start it again, run `docker compose up -d db`.

### Run the tests

From the top folder of the project, in a free terminal. The Go tests start their own temporary databases, so yours is not touched.

```bash
(cd backend && go test ./...)        # Docker must be running
(cd frontend && bun run typecheck)
(cd frontend && bun run test:run)
```

### Contribute code

[Issues](https://github.com/mtrifilo/psychic-homily-web/issues) and pull requests are welcome. For anything larger than a small fix, open an issue first. Then make a fork, and send the pull request from there.

- Keep each pull request to one change, and add tests for it. Run the tests for the part you changed; you do not need to run them all.
- If you change the API, run `bun run api:types` in `frontend/` and include the result. The API does not need to be running.
- If you change how a page looks, add light and dark screenshots to the pull request.
- In the pull request, list what you ran under `## Test plan` as `- [x]` items, and add the line `Tested commit: <commit id>`. An automatic check looks for both. Update the id when you push again.

## License

MIT License

Copyright (c) 2025-2026 Psychic Homily

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
