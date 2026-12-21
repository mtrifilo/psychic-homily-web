import { test as base } from './auth'

/**
 * The combined fixtures for a spec whose every case drives only an auth
 * fixture's page (`authenticatedPage`, `adminPage`). There the error watcher
 * would sit on the default page, blank and unused (./error-detection.ts, WHEN
 * IT IS ARMED), and building it costs a browser context of its own, whose
 * close a loaded CI shard has hung on for more than 24 s. Here `errors` is
 * always empty and no default page is built.
 */
export const test = base.extend({
  errors: async ({}, runFixture) => {
    await runFixture([])
  },
})

export { expect } from './auth'
