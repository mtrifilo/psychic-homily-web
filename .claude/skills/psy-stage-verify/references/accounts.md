# Test accounts, sign-in links, stage email and the bypass

The driver signs in and passes the bypass by itself. Read this to create an account, to end its sessions, after a leak, or to read stage's email.

## The accounts

| Role | Recognised by | Admin | Address must be | Made by |
| --- | --- | --- | --- | --- |
| `admin` | the one admin-flagged account whose address ends with the `+psy-stage-admin@` tag (the anchor) | yes | verified | hand |
| `user` | the anchor's mailbox with the `+psy-stage-user@` tag | no | verified | hand |
| `user2` | the anchor's mailbox with the `+psy-stage-user2@` tag | no | verified | `create` |
| `unverified` | the anchor's mailbox with the `+psy-stage-unverified@` tag | no | **unverified** | `create` |

All four are plus-addresses of the owner's mailbox, so stage's emails to them reach the owner. Never write the full address anywhere (PR, ticket, comment, commit, screenshot); refer to an account by its role or tag. Agents may write test data on stage only through these accounts. The rules live in one table, `testAccounts` in `backend/internal/stageguard/accounts.go`; the driver's copy of the admin, verified and creatable columns is `ROLE_ACCOUNTS` in `frontend/stage-verify/signin.ts`, and a driver test fails when the two differ.

What each is for: `user2` is a second ordinary person, for a flow where one person's action reaches another (a reply, a follow, a notification someone else caused). `unverified` shows what a signed-in person whose address is not verified sees (the Settings badge, the submission gate); `settings.account-unverified` is its entry. A sign-in link does not verify an address (the magic-link handler never writes `email_verified`; only the verification confirm does), so signing in as `unverified` keeps it unverified.

Tier: stage's test accounts are `new_user` (the accounts `create` registers get the default tier, and `user` and `admin` were `new_user` on 2026-12-13), so a comment or reply posted by `user`, `user2` or `unverified` waits in moderation and notifies no one; `admin`'s posts are visible and notify at once, because the admin flag skips moderation. A local stack's seeded `user` and `user2` (`e2e-user`, `e2e-user-1`) are `contributor`, so the same flow behaves differently there. Check a flow that one account's post drives against that before reporting a defect. Rows `user2` or `unverified` leave on `stage-seed` rows (a follow, a save, a reply on a seeded show or venue) make `stage-seed clean` refuse, because it owns only `user` and `admin` rows; undo them through the product first.

The accounts live in stage's `users` table, so a stage-to-production data restore would copy them; whoever runs one decides what happens to them.

After signing in, the driver reads the profile and refuses to run if the account's admin flag or verified state does not match the role.

### Create an account: `create`

From `backend/`, like the sign-in command. A dry run unless `--confirm`; it never touches `user` or `admin` and never sets the admin flag.

```bash
go run ./cmd/stage-sign-in-link create --role user2                 # dry run: says what it would do
go run ./cmd/stage-sign-in-link create --role user2 --confirm
go run ./cmd/stage-sign-in-link create --role unverified --confirm
```

- No account yet: it signs one up through stage's own `POST https://stage.api.psychichomily.com/auth/register` (a random password that is never kept, the adult date-of-birth fixture, this checkout's terms and privacy versions), so the account is unverified and stage emails it a verification link. The account signs in only by link.
- `unverified` with a verified address (someone followed its email, or a test verified it): `--confirm` sets `email_verified` back to false in one guarded single-row update. The driver and the sign-in command both refuse the role in that state and name this command.
- `user2` registered but unverified: it says so and writes nothing. Only when the next bullet allows it, verify it by following the product's verification email: find the message as [Stage email](#stage-email) says (recipient filter on the `+psy-stage-user2@` address only), and follow its link with the driver as a visitor, passing the steps through process substitution so no file holds the token (`--file <(printf '%s' '[{"action":"goto","path":"/verify-email?token=..."},{"action":"expect","check":"visible","target":{"textMatches":"Email confirmed"}}]')`). The token is a credential: never write it into a file, a comment or a log. The link works for 24 hours; if the mail is lost or expired, ask the owner to request a sign-in link for that address on stage's sign-in page, which answers an unverified account with a fresh verification email. The owner then follows that email, or tells you in so many words to follow it.
- Follow a verification email only for an account `create` registered in front of you (its output said `Registered by this run.` minutes before the mail arrived), or when the owner has told you to follow that one. Stage accepts public sign-ups, so an existing account `create` did not register in front of you (`Existing account: registered <time>, not by this run.`) is used only when its id and registered time match the record below, or the owner says so; otherwise, verified or not, do not verify or use it: tell the owner. If `create --confirm` fails after it started the sign-up, nobody can tell whose account now exists: do not verify or use it, and tell the owner. `create` and the sign-in command refuse outright an account that holds a passkey or a connected provider, which `create` never makes.
- **Record of the accounts `create` made.** `unverified`: id 6, registered 2026-12-13T06:39:53Z, unverified. `user2`: id 7, registered 2026-12-13T06:39:59Z, verified the same day through its own verification email. Update this record whenever `create` registers one again.
- Otherwise it reports the account as it is and writes nothing, so a second run is always safe.

### End every session an account holds: `revoke`

```bash
go run ./cmd/stage-sign-in-link revoke --role user                  # dry run
go run ./cmd/stage-sign-in-link revoke --role user --confirm
go run ./cmd/stage-sign-in-link revoke --all --confirm              # every test account that exists
```

It ends every session the account holds (browser sessions and CLI tokens, through the product's own `RevokeAllSessions`) and prints role, id and the new `sessions_valid_after`, after the transaction commits; a refusal for any account writes nothing. A link minted afterwards works as before. `--all` skips a role whose account does not exist yet.

What it does not end, and it says so when it runs:
- **A sign-in link minted before it.** The link still signs in, and starts a new full-length session, until it expires (at most 15 minutes after it was minted; revoke prints the latest such time). After a leaked link, run `revoke` now and again once that time has passed.
- **API tokens, calendar feeds, passkeys and connected providers.** A leaked session could have added one before the revoke. Report every leak of a link or a session cookie to the owner as well; `revoke` contains the sessions, it does not close the incident.

Run it after any suspected leak of a sign-in link or a session cookie (as above), and at each promote.

## Get a sign-in link by hand

The driver does this itself; by hand only when you must. From `backend/` in a checkout that matches the commit deployed on stage (the Railway CLI is linked to the project there). `--out` takes an absolute path; use your session scratchpad, never the checkout:

```bash
go run ./cmd/stage-sign-in-link --role user --dry-run                    # target and account, mints nothing
go run ./cmd/stage-sign-in-link --role user --out /abs/scratchpad/link.txt # mode-600 file
```

The command reads stage's signing key and database address from Railway at run time and keeps them in memory. It refuses unless Railway describes stage, the backend's database is the database it reads, and that database's host is not production's; it mints only for the accounts above, each active and in its role's state (admin flag and verified address as the table says). `--stdout` exists for a human at a terminal; an agent never uses it, because tool output is kept in the transcript and the token carries the account's address.

**The link is a credential for 15 minutes.** It is not single-use: anyone holding it can sign in as that account, as many times as they like, until it expires, and each sign-in starts a full-length session that outlives the link. Never paste it into a PR, ticket, comment, chat or log, never print it in a transcript, and `rm` the file when done. If one leaks, stop and report it to the owner, run `revoke --role <role> --confirm`, and run it again once the link's expiry has passed (the revoke section says why).

## Stage email

Stage sends real email (Resend is configured on the stage backend). The test accounts are plus-addresses of the owner's mailbox, so stage's mail to them lands there, and the Gmail connector can read it. The owner's rule (2026-12-06): agents read stage's email through the connector, searching ONLY for mail sent to the test addresses.

**Finding a message.** Search with a recipient filter on the plus-addresses you need (one or more of the four tags) and a time window, nothing broader:

```
to:<mailbox>+psy-stage-user@<domain> OR to:<mailbox>+psy-stage-admin@<domain> newer_than:1d
to:<mailbox>+psy-stage-user2@<domain> newer_than:1h
```

`<mailbox>@<domain>` is the mailbox the Gmail connector is signed in to. Type the full addresses only into the search call; never write them into a file, a command, a comment, a PR, a ticket, a commit or a log (refer to the accounts by role or tag). Narrow the window to the minutes around the action that sent the mail (`after:`/`before:` take epoch seconds). Read sender, subject and date from the search results first; open a body only when the check needs it. On 2026-12-12 this search (with `newer_than:14d`) returned exactly the two account-verification emails of 2026-12-06 and nothing else.

**A body is a transcript entry.** Reading a message puts every link in it into the session transcript. A sign-in link, a verification link or a password-reset link is a credential for as long as it is valid; an alert email's unsubscribe link carries a token that acts for the account. Never copy one into a file or comment, never open it outside the driver (the one exception is verifying `user2`, through the driver by process substitution, as [Create an account](#create-an-account-create) describes), and if one reaches anything that is kept or shared, stop and report it to the owner and run `revoke` for that account.

**Following the primary link.** When the link is an ordinary site link (a venue page with `#added-<day>`, a show), take its PATH and fragment only, and run it with `steps` (a `goto` of that path, then the checks) or the matching entry. A sign-in link is not followed by hand: the driver's own sign-in covers signing in. A verification link is followed only to verify `user2` (see [Create an account](#create-an-account-create)), with the driver as a visitor, never in any other browser or with any other tool.

**What to record as evidence:** which account (by role or tag), the sender, the subject, the received time in UTC, the primary link's path and fragment (never a host with a query, never a token), and the driver run that followed it. Never a screenshot of the mail itself, and never a body pasted into a PR.

**What sends mail on stage.** Account mail (verification, sign-in link, password reset) comes from the auth handlers; the calendar steps email from "Email me the steps"; alert and digest email only to an account that opted in (email alerts are off unless turned on). `stage-seed` sends none: its alert batches are written as already dispatched. Clicking a control that sends mail is a write on stage; do it only as a test account and only when the check is about that mail. No agent has yet triggered a stage email and followed its link end to end; the first one to do so should note here how it went.

## The Vercel bypass

`stage.psychichomily.com` is behind Vercel protection. The bypass is exchanged for a cookie once and is never a browser header: Playwright's `extraHTTPHeaders` sends a header to every host a page calls, and the headers of a routed request also go to every redirect it follows. The driver makes ONE request outside the browser, with the runtime's own `fetch` and `redirect: 'manual'` (so no hop can carry the secret anywhere), to exactly `https://stage.psychichomily.com/robots.txt` with the bypass and `x-vercel-set-bypass-cookie: true`. Stage answers 307 with a host-only `_vercel_jwt` cookie; the driver refuses any cookie whose `Domain` is not the stage host and adds the rest to the browser context for the stage origin. If you script outside the driver, do the same; do not log `page.url()` on the magic-link page (it holds the token). Under Bun, Playwright's `context.request` fails on a response that sets a cookie, so do not use it for the exchange.
