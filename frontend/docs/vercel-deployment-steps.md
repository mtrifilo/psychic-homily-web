# Vercel Deployment Setup - Remaining Steps

## Branching Strategy

A single Vercel project handles both environments:

| Environment | Branch | Domain | Trigger |
|-------------|--------|--------|---------|
| **Stage** | `main` | `stage.psychichomily.com` | Merges to `main` |
| **Production** | `production` | `psychichomily.com` | Merges to `production` |

**Workflow:**
1. Develop on feature branches
2. Merge to `main` → auto-deploys to Stage
3. When ready, merge `main` to `production` → auto-deploys to Production

---

## Completed by Claude

1. **CORS settings verified** - Backend already supports staging at `backend/internal/config/config.go:237-274`:
   - Production: `psychichomily.com`, `www.psychichomily.com`
   - Stage: `stage.psychichomily.com`, `www.stage.psychichomily.com`
   - Can also set `CORS_ALLOWED_ORIGINS` env var for custom origins

2. **Vercel CLI installed** - `vercel` v50.4.9 is available globally via bun

3. **Build errors fixed** - Added Suspense boundaries to:
   - `frontend/app/collection/page.tsx`
   - `frontend/app/verify-email/page.tsx`

   The commit (`b70955e`) is on the `stage` branch but **not pushed yet**.

---

## Remaining Manual Steps

### 1. Create Production Branch & Push Changes

```bash
# Ensure main has the Suspense fix
git checkout main
git cherry-pick b70955e  # if not already on main
git push origin main

# Create production branch from main
git checkout -b production
git push -u origin production
```

### 2. Vercel Project Setup (Web UI)

1. Go to [vercel.com](https://vercel.com) and sign in
2. Click **Add New Project**
3. Import `psychic-homily-web` from GitHub
4. Configure:
   - **Root Directory:** `frontend`
   - **Framework:** Next.js (auto-detected)
   - **Build Command:** `bun run build` (or leave default `npm run build`)
5. After project creation, go to **Project Settings → Git**:
   - Change **Production Branch** from `main` to `production`

### 3. Environment Variables (Vercel Dashboard)

Set these in **Project Settings → Environment Variables**:

#### Production Environment

| Variable | Value |
|----------|-------|
| `NEXT_PUBLIC_API_URL` | `https://api.psychichomily.com` |
| `BACKEND_URL` | `https://api.psychichomily.com` |
| `NEXT_PUBLIC_OAUTH_BACKEND_URL` | Optional. `https://api.psychichomily.com` |
| `ANTHROPIC_API_KEY` | Your API key |
| `INTERNAL_API_SECRET` | Generate a secure secret (>=32 chars) |
| `PAGE_REFRESH_SECRET` | Optional. A separate secret (>=32 chars, `openssl rand -hex 32`; a shorter value is treated as unset) that authorizes `POST /api/internal/revalidate` and nothing else. Server-only, never `NEXT_PUBLIC_`. Redeploy after changing or removing it. |
| `SERVER_READ_SECRET` | The Railway backend's current secret as ONE value (>=32 chars, `openssl rand -hex 32`); while the backend holds `new,old`, this holds `new` only. Server-only, never `NEXT_PUBLIC_`. Redeploy after changing it. |

`NEXT_PUBLIC_OAUTH_BACKEND_URL` is the origin the Google sign-in button
redirects to. It defaults to `NEXT_PUBLIC_API_URL`, so leaving it unset is
correct in any environment where the data base is already the backend's own
origin, which is every deployed environment today. Set it only where the two
differ: `NEXT_PUBLIC_API_URL` may point at the same-origin `/api` proxy (that
is what `scripts/dispatch/stack-up.sh --mode=isolated` does, so browser
requests carry the SameSite=Lax `auth_token`), and a full-page OAuth redirect
does not survive that proxy. See `frontend/lib/api-base.ts`.

`INTERNAL_API_SECRET` is one of the two secrets that authorize
`POST /api/internal/revalidate`, which out-of-band writers (the `ph` ingest
CLI) call to refresh ISR pages they changed. The value
set here must equal the `PH_INTERNAL_API_SECRET` exported on the host that runs
`ph`. The endpoint compares the two directly and never talks to the Go
backend, so it does not have to match the backend's copy (sharing one value
across all three is simply the easiest way to keep them in step).

`PAGE_REFRESH_SECRET` is the other value the same endpoint accepts, in the same
`x-internal-secret` header. It authorizes page refreshes only: the Go backend's
admin bypass never accepts it, so it is the value to give an automated sender
instead of `INTERNAL_API_SECRET`. It must be at least 32 characters, the same
floor the backend applies to `INTERNAL_API_SECRET`; a value from
`openssl rand -hex 32` satisfies it. A shorter value is treated as unset: it
never authorizes a caller, and the endpoint reports that once per server
instance (naming the variable, never the value).

A caller is accepted when its header matches a variable that is set and usable
(a `PAGE_REFRESH_SECRET` under 32 characters counts as unset), so either
variable alone keeps the endpoint working, and unsetting one does not close it
while the other is set and usable. Unsetting `INTERNAL_API_SECRET` does lock out `ph`
unless its `PH_INTERNAL_API_SECRET` is switched to the `PAGE_REFRESH_SECRET`
value; its ingested changes then stay cached until their revalidate window
expires. With both unset the endpoint answers 401 to every caller. Adding,
rotating or removing either value takes effect at the next deployment, so
redeploy after changing one.

`SERVER_READ_SECRET` is sent as `X-Server-Read-Secret` on the server-side
reads the frontend makes to the Go backend from page renders, the `proxy.ts`
existence checks, the share-card route and the sitemap (the dev `/api` relay
deliberately sends none, and a read that forwards a viewer's session is
metered on that viewer's own bucket). A matching value lets those reads skip
the anonymous per-IP public-read limiter that they otherwise share with every
scraper behind the same Vercel egress address; a missing or wrong value falls
back to the anonymous limits (fail closed), so a render can still be refused
with a 429 and serve a real page as not-found. This side holds ONE value: a
comma makes it send no header at all. The backend may hold `new,old` while
rotating; set `new` here and redeploy (Vercel env changes apply to the next
deployment), then let the backend drop `old`. After a deploy, confirm the
backend's startup event `public_read_server_read_exemption` shows
`enabled=true` (written only when its `ENABLE_PUBLIC_READ_RATE_LIMITS=1` is
set; production logs may be JSON, so search for the event name) and, once
there is traffic, that `server_read_exempt=true` appears on its 10%-sampled
rate-limit lines.

#### Preview Environment (for staging via `main` branch)

| Variable | Value |
|----------|-------|
| `NEXT_PUBLIC_API_URL` | `https://api-stage.psychichomily.com` (or same as prod) |
| `BACKEND_URL` | `https://api-stage.psychichomily.com` (or same as prod) |
| `NEXT_PUBLIC_OAUTH_BACKEND_URL` | Optional, as above. Same value as `NEXT_PUBLIC_API_URL` |
| `ANTHROPIC_API_KEY` | Your API key |
| `INTERNAL_API_SECRET` | Same or different secret, but it must be SET, and `ph` must export the matching value when targeting this deployment |
| `PAGE_REFRESH_SECRET` | Optional, as above. Redeploy after changing or removing it |
| `SERVER_READ_SECRET` | The stage backend's current secret as ONE value (never the `new,old` pair); without it the exemption is off and server renders share the anonymous public-read buckets. Redeploy after changing it. |

### 4. Custom Domains (Vercel Dashboard)

Go to **Project Settings → Domains**:

1. Add `psychichomily.com` → assign to Production (`production` branch)
2. Add `www.psychichomily.com` → redirect to apex domain
3. Add `stage.psychichomily.com` → assign to `main` branch

### 5. DNS Records (name.com)

Log into name.com and update DNS:

| Type | Host | Value | TTL |
|------|------|-------|-----|
| A | @ | `76.76.21.21` | 300 |
| CNAME | www | `cname.vercel-dns.com` | 300 |
| CNAME | stage | `cname.vercel-dns.com` | 300 |

**Note:** Vercel will show exact records needed in their domain configuration UI.

### 6. Backend CORS (Coolify)

Update `CORS_ALLOWED_ORIGINS` environment variable in your backend deployment:

```
https://psychichomily.com,https://www.psychichomily.com,https://stage.psychichomily.com
```

### 7. Disable Netlify

After verifying Vercel deployment works:
1. Test both production and staging environments
2. Disable or delete the Netlify site

---

## Verification Checklist

- [ ] `production` branch created from `main`
- [ ] Both `main` and `production` branches pushed to origin
- [ ] Vercel project created with `frontend` as root directory
- [ ] Production branch set to `production` in Vercel Git settings
- [ ] Environment variables set for Production and Preview
- [ ] Custom domains added in Vercel
- [ ] DNS records updated at name.com
- [ ] SSL certificates issued (automatic via Vercel)
- [ ] Production site loads at psychichomily.com
- [ ] Stage site loads at stage.psychichomily.com
- [ ] API calls work (check browser Network tab)
- [ ] Auth/OAuth flow works
- [ ] Backend CORS updated in Coolify

---

## Optional: Vercel CLI Commands

```bash
# Link project (run from frontend directory)
cd frontend
vercel link

# Deploy current branch to preview
vercel

# Deploy to production (use sparingly - prefer git merge to production branch)
vercel --prod

# Set environment variable interactively
vercel env add ANTHROPIC_API_KEY
```

## Git Workflow Reference

```bash
# Deploy to Stage: merge feature branch to main
git checkout main
git merge feature/my-feature
git push origin main  # Triggers Stage deployment

# Deploy to Production: merge main to production
git checkout production
git merge main
git push origin production  # Triggers Production deployment
```
