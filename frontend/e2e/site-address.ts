/**
 * The two addresses of the site under test.
 *
 * On production the backend's FRONTEND_URL is the www address, while pages are
 * served without www and www answers 308. A link the backend builds therefore
 * never has the page's own origin. With one address here, code that compares
 * the two passes every spec and breaks on production.
 *
 * The second address differs only in its port, and cookies ignore ports, so a
 * redirect through it (an OAuth callback) keeps the session, as on production.
 */

import * as http from 'http'

/** Where pages are served. */
export const PAGE_ORIGIN = 'http://localhost:3000'

const REDIRECT_PORT = 3010

/** The backend's FRONTEND_URL: redirects to PAGE_ORIGIN, keeping the path. */
export const BACKEND_FRONTEND_URL = `http://localhost:${REDIRECT_PORT}`

/** Serve BACKEND_FRONTEND_URL. Resolves to the function that stops it. */
export function startSiteRedirect(): Promise<() => Promise<void>> {
  const server = http.createServer((req, res) => {
    res.writeHead(308, { Location: `${PAGE_ORIGIN}${req.url ?? '/'}` })
    res.end()
  })
  return new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(REDIRECT_PORT, 'localhost', () => {
      server.unref()
      resolve(
        () =>
          new Promise(stopped => {
            server.close(() => stopped())
            server.closeAllConnections()
          })
      )
    })
  })
}
