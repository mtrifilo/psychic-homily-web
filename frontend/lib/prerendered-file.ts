import { statSync } from 'node:fs'
import { join } from 'node:path'
import {
  getRouteCacheKey,
  type ResponseCacheOwner,
} from 'next/dist/server/lib/route-cache-key'

/**
 * Where `next build` may have put a prerendered path, relative to `.next` and
 * without the extension. Right after a build, one of the two exists.
 *
 * A build with a platform adapter, which is every Vercel build, files its
 * prerenders by source route. A plain `next build` files them by path. Next's
 * own function names the first, so a changed scheme moves with it; a post-build
 * check that knew only the second would refuse every deploy.
 */
export function prerenderedFiles(
  pathname: string,
  routeKind: 'APP_PAGE' | 'APP_ROUTE',
  sourceRoute: string
): string[] {
  // Next declares the kind as a const enum, whose values are these strings.
  const kind = routeKind as ResponseCacheOwner['kind']
  return [`server/app${pathname}`, `server${getRouteCacheKey(pathname, { kind, sourceRoute })}`]
}

/**
 * Whether the build wrote `file` (relative to `.next`) with something in it. An
 * empty file is a rendered-but-empty document, which cannot be served either.
 */
export function hasContent(buildDir: string, file: string): boolean {
  return (statSync(join(buildDir, file), { throwIfNoEntry: false })?.size ?? 0) > 0
}
