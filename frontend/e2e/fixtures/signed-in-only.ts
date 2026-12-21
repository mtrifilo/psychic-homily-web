import { test as base } from './auth'

const NO_DEFAULT_PAGE =
  'This spec builds no default page (fixtures/signed-in-only.ts): drive authenticatedPage or adminPage, or import ../fixtures instead.'

/**
 * The combined fixtures for a spec whose every case drives only an auth
 * fixture's page (`authenticatedPage`, `adminPage`). There the error watcher
 * would sit on the default page, blank and unused (./error-detection.ts, WHEN
 * IT IS ARMED), and building it costs a browser context of its own, whose
 * close can hang on a loaded CI shard. Here `errors` is always empty, and a
 * case that asks for the default `page` or `context` fails at once rather
 * than run with no error watcher.
 */
export const test = base.extend({
  errors: async ({}, runFixture) => {
    await runFixture([])
  },
  context: async ({}) => {
    throw new Error(NO_DEFAULT_PAGE)
  },
  page: async ({}) => {
    throw new Error(NO_DEFAULT_PAGE)
  },
})

export { expect } from './auth'
