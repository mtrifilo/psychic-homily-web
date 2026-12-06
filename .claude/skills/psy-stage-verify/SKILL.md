---
name: psy-stage-verify
description: Sign in on STAGE (stage.psychichomily.com) as a dedicated test user or test admin, without anyone's real credentials, to check a signed-in or admin surface. Use when an agent must verify notifications, library, settings, the calendar panel, an admin page, or any other signed-in page on stage. Covers the two test accounts, the stage-sign-in-link command, the 15-minute link rule, and the Vercel bypass cookie exchange. Stage only; never production.
---

# psy-stage-verify: signing in on stage as a test account

Stage only. Nothing here works against production, and nothing here may be pointed at it.

## The two accounts

| Role | Recognised by | Admin |
| --- | --- | --- |
| `user` | address ends with the `+psy-stage-user@` tag | no |
| `admin` | address ends with the `+psy-stage-admin@` tag | yes |

Both are plus-addresses of the owner's mailbox, so stage's emails to them reach the owner. Never write the full address anywhere (PR, ticket, comment, commit, screenshot); refer to an account by its role or tag. Agents may write test data on stage only through these two accounts.

## Get a sign-in link

From `backend/` in a checkout at `origin/main` (the Railway CLI is linked to the project there):

```bash
go run ./cmd/stage-sign-in-link --role user --dry-run                 # target and account, mints nothing
go run ./cmd/stage-sign-in-link --role user --out "$SCRATCH/link.txt"   # mode-600 file (default form)
go run ./cmd/stage-sign-in-link --role admin --stdout                  # explicit opt-in to stdout
```

The command reads stage's signing key and database address from Railway at run time and keeps them in memory. It refuses unless Railway describes stage and the database host is not production's, and it mints only for the two accounts above (verified, active, with the admin flag matching the role).

**The link is a credential for 15 minutes.** It signs anyone in as that account until it expires. Never paste it into a PR, ticket, comment, chat or log, never print it in a transcript, and `rm -P` the file when done. If one leaks, say so; a leaked link stops working after 15 minutes, but report it anyway.

## Open it behind the Vercel bypass

`stage.psychichomily.com` is behind Vercel protection. Exchange the bypass for a cookie once, on the stage host only; never attach the header to every request (Playwright `extraHTTPHeaders` sends it to other hosts too):

```js
const ctx = await browser.newContext();
await ctx.request.get('https://stage.psychichomily.com/robots.txt', {
  headers: {
    'x-vercel-protection-bypass': process.env.VERCEL_PROTECTION_BYPASS,
    'x-vercel-set-bypass-cookie': 'true',
  },
});
const page = await ctx.newPage();
await page.goto(fs.readFileSync(linkFile, 'utf8').trim()); // shows "Welcome back!"
```

`VERCEL_PROTECTION_BYPASS` is exported by the owner's `~/.zshrc`; agent shells may need it read from there. Check it by length only, never print it. Do not log `page.url()` on the magic-link page: it holds the token.

## Evidence

Redact the account's address in every screenshot (replace text nodes and input values containing the tag before capturing). Do not screenshot admin pages that list other users.

## Not here yet

A browser driver, seeded test data, reading stage's emails and a feature map arrive with PSY-2674 to PSY-2677.
