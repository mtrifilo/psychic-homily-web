/**
 * The `environment` label every frontend Sentry event carries, named after
 * the deployment rather than the build mode: `NODE_ENV` is `production` in
 * every Vercel build, stage and pull request previews included.
 *
 * `production`, `stage` and `development` are the labels the backend
 * reports. `preview` is a pull request deployment. Stage is the preview
 * deployment of the `main` branch; a preview whose branch is unknown is
 * labelled `preview`, never `stage` or `production`, so an unproven
 * deployment can never pass for the live site.
 *
 * This module imports nothing, so the edge bundle pays only for these
 * functions.
 */

export type SentryEnvironment = 'production' | 'stage' | 'preview' | 'development'

const STAGE_BRANCH = 'main'

/**
 * Maps Vercel's environment name and the deployment's git branch to a label.
 * Any environment Vercel does not name `production` or `preview`, an absent
 * one included, is `development`.
 */
export function labelDeployment(
  vercelEnv: string | undefined,
  gitBranch: string | undefined
): SentryEnvironment {
  if (vercelEnv === 'production') return 'production'
  if (vercelEnv === 'preview') {
    return gitBranch === STAGE_BRANCH ? 'stage' : 'preview'
  }
  return 'development'
}

/** For the Node.js and edge runtimes, which read Vercel's variables at runtime. */
export function serverSentryEnvironment(): SentryEnvironment {
  return labelDeployment(
    process.env.VERCEL_ENV,
    process.env.VERCEL_GIT_COMMIT_REF
  )
}

/**
 * For browser code. Next.js inlines a `NEXT_PUBLIC_` variable into the client
 * bundle only where it is written as a literal `process.env.NAME` member
 * access, so these two reads must stay literal: a computed key or a
 * destructured `process.env` reads `undefined` in the browser.
 *
 * Vercel sets these two names in its builds only while the project's
 * "Automatically expose System Environment Variables" setting is on; without
 * them every browser event, the live site's included, is labelled
 * `development`.
 */
export function browserSentryEnvironment(): SentryEnvironment {
  return labelDeployment(
    process.env.NEXT_PUBLIC_VERCEL_ENV,
    process.env.NEXT_PUBLIC_VERCEL_GIT_COMMIT_REF
  )
}
