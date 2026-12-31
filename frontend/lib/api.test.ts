import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import { AuthError, AuthErrorCode } from './errors'


// We need to test the module functions, but getApiBaseUrl runs at module load time
// So we'll test the exported functions and mock fetch for apiRequest tests

describe('API Module', () => {
  // Store original env
  const originalEnv = { ...process.env }

  beforeEach(() => {
    vi.resetModules()
  })

  afterEach(() => {
    process.env = { ...originalEnv }
    vi.restoreAllMocks()
  })

  describe('getApiBaseUrl behavior', () => {
    it('uses NEXT_PUBLIC_API_URL when set', async () => {
      process.env.NEXT_PUBLIC_API_URL = 'https://custom-api.example.com'

      const { API_BASE_URL } = await import('./api')

      expect(API_BASE_URL).toBe('https://custom-api.example.com')
    })

    it('uses production URL in production mode', async () => {
      delete process.env.NEXT_PUBLIC_API_URL
      ;(process.env as Record<string, string>).NODE_ENV = 'production'

      const { API_BASE_URL } = await import('./api')

      expect(API_BASE_URL).toBe('https://api.psychichomily.com')
    })

    it('uses /api proxy in development browser-side', async () => {
      delete process.env.NEXT_PUBLIC_API_URL
      ;(process.env as Record<string, string>).NODE_ENV = 'development'
      // jsdom provides window, so this simulates browser environment

      const { API_BASE_URL } = await import('./api')

      // In browser during development, uses Next.js API proxy
      expect(API_BASE_URL).toBe('/api')
    })
  })

  describe('API_ENDPOINTS', () => {
    it('has auth endpoints', async () => {
      const { API_ENDPOINTS, API_BASE_URL } = await import('./api')

      expect(API_ENDPOINTS.AUTH.LOGIN).toBe(`${API_BASE_URL}/auth/login`)
      expect(API_ENDPOINTS.AUTH.LOGOUT).toBe(`${API_BASE_URL}/auth/logout`)
      expect(API_ENDPOINTS.AUTH.REGISTER).toBe(`${API_BASE_URL}/auth/register`)
      expect(API_ENDPOINTS.AUTH.PROFILE).toBe(`${API_BASE_URL}/auth/profile`)
      expect(API_ENDPOINTS.AUTH.REFRESH).toBe(`${API_BASE_URL}/auth/refresh`)
    })

    it('has dynamic auth endpoints', async () => {
      const { API_ENDPOINTS, API_BASE_URL } = await import('./api')

      expect(API_ENDPOINTS.AUTH.OAUTH_LOGIN('google')).toBe(
        `${API_BASE_URL}/auth/login/google`
      )
      expect(API_ENDPOINTS.AUTH.OAUTH_CALLBACK('github')).toBe(
        `${API_BASE_URL}/auth/callback/github`
      )
    })

    it('has shows endpoints', async () => {
      const { API_ENDPOINTS, API_BASE_URL } = await import('./api')

      expect(API_ENDPOINTS.SHOWS.SUBMIT).toBe(`${API_BASE_URL}/shows`)
      expect(API_ENDPOINTS.SHOWS.UPCOMING).toBe(`${API_BASE_URL}/shows/upcoming`)
      expect(API_ENDPOINTS.SHOWS.GET(123)).toBe(`${API_BASE_URL}/shows/123`)
      expect(API_ENDPOINTS.SHOWS.UPDATE('456')).toBe(`${API_BASE_URL}/shows/456`)
      expect(API_ENDPOINTS.SHOWS.DELETE(789)).toBe(`${API_BASE_URL}/shows/789`)
    })

    it('has artists endpoints', async () => {
      const { API_ENDPOINTS, API_BASE_URL } = await import('./api')

      expect(API_ENDPOINTS.ARTISTS.SEARCH).toBe(`${API_BASE_URL}/artists/search`)
      expect(API_ENDPOINTS.ARTISTS.GET(42)).toBe(`${API_BASE_URL}/artists/42`)
      expect(API_ENDPOINTS.ARTISTS.SHOWS(42)).toBe(
        `${API_BASE_URL}/artists/42/shows`
      )
    })

    it('has venues endpoints', async () => {
      const { API_ENDPOINTS, API_BASE_URL } = await import('./api')

      expect(API_ENDPOINTS.VENUES.LIST).toBe(`${API_BASE_URL}/venues`)
      expect(API_ENDPOINTS.VENUES.SEARCH).toBe(`${API_BASE_URL}/venues/search`)
      expect(API_ENDPOINTS.VENUES.GET(10)).toBe(`${API_BASE_URL}/venues/10`)
      expect(API_ENDPOINTS.VENUES.UPDATE(10)).toBe(`${API_BASE_URL}/venues/10`)
    })

    it('has saved shows endpoints', async () => {
      const { API_ENDPOINTS, API_BASE_URL } = await import('./api')

      expect(API_ENDPOINTS.SAVED_SHOWS.LIST).toBe(`${API_BASE_URL}/saved-shows`)
      expect(API_ENDPOINTS.SAVED_SHOWS.SAVE(5)).toBe(
        `${API_BASE_URL}/saved-shows/5`
      )
      expect(API_ENDPOINTS.SAVE_COUNTS.SHOW(10)).toBe(
        `${API_BASE_URL}/shows/10/saves`
      )
      expect(API_ENDPOINTS.SAVE_COUNTS.BATCH).toBe(
        `${API_BASE_URL}/shows/saves/batch`
      )
    })

    it('has admin endpoints', async () => {
      const { API_ENDPOINTS, API_BASE_URL } = await import('./api')

      expect(API_ENDPOINTS.ADMIN.SHOWS.PENDING).toBe(
        `${API_BASE_URL}/admin/shows/pending`
      )
      expect(API_ENDPOINTS.ADMIN.SHOWS.APPROVE(1)).toBe(
        `${API_BASE_URL}/admin/shows/1/approve`
      )
      expect(API_ENDPOINTS.ADMIN.VENUES.VERIFY(2)).toBe(
        `${API_BASE_URL}/admin/venues/2/verify`
      )
    })
  })

  describe('apiRequest', () => {
    beforeEach(() => {
      vi.stubGlobal('fetch', vi.fn())
    })

    afterEach(() => {
      vi.unstubAllGlobals()
    })

    it('makes request with correct default headers', async () => {
      const mockResponse = {
        ok: true,
        status: 200,
        json: () => Promise.resolve({ data: 'test' }),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')
      await apiRequest('/test-endpoint')

      expect(fetch).toHaveBeenCalledWith(
        '/test-endpoint',
        expect.objectContaining({
          credentials: 'include',
          headers: expect.objectContaining({
            'Content-Type': 'application/json',
          }),
        })
      )
    })

    it('merges custom headers with defaults', async () => {
      const mockResponse = {
        ok: true,
        status: 200,
        json: () => Promise.resolve({ data: 'test' }),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')
      await apiRequest('/test', {
        headers: { 'X-Custom-Header': 'value' },
      })

      expect(fetch).toHaveBeenCalledWith(
        '/test',
        expect.objectContaining({
          headers: expect.objectContaining({
            'Content-Type': 'application/json',
            'X-Custom-Header': 'value',
          }),
        })
      )
    })

    it('returns parsed JSON on success', async () => {
      const responseData = { success: true, data: { id: 1 } }
      const mockResponse = {
        ok: true,
        status: 200,
        json: () => Promise.resolve(responseData),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')
      const result = await apiRequest('/test')

      expect(result).toEqual(responseData)
    })

    it('returns undefined for 204 No Content', async () => {
      const mockResponse = {
        ok: true,
        status: 204,
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')
      const result = await apiRequest('/test')

      expect(result).toBeUndefined()
    })

    it('injects request ID from header into response', async () => {
      const headers = new Headers()
      headers.set('X-Request-ID', 'req-from-header')

      const mockResponse = {
        ok: true,
        status: 200,
        json: () => Promise.resolve({ data: 'test' }),
        headers,
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')
      const result = await apiRequest<{ data: string; request_id?: string }>(
        '/test'
      )

      expect(result.request_id).toBe('req-from-header')
    })

    it('does not overwrite existing request_id in response', async () => {
      const headers = new Headers()
      headers.set('X-Request-ID', 'header-id')

      const mockResponse = {
        ok: true,
        status: 200,
        json: () => Promise.resolve({ data: 'test', request_id: 'body-id' }),
        headers,
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')
      const result = await apiRequest<{ data: string; request_id?: string }>(
        '/test'
      )

      expect(result.request_id).toBe('body-id')
    })

    it('throws AuthError for 401 responses', async () => {
      const mockResponse = {
        ok: false,
        status: 401,
        statusText: 'Unauthorized',
        json: () =>
          Promise.resolve({
            message: 'Token expired',
            error_code: 'TOKEN_EXPIRED',
            request_id: 'req-401',
          }),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect((error as Error).name).toBe('AuthError')
        expect((error as { code: string }).code).toBe('TOKEN_EXPIRED')
        expect((error as { requestId: string }).requestId).toBe('req-401')
        expect((error as { status: number }).status).toBe(401)
      }
    })

    it.each([
      ['a signed-out answer to the profile read', '/auth/profile', 401, 'GET', 0],
      ['a signed-out answer to a background profile read', '/auth/profile?background=true', 401, 'GET', 0],
      ['a 5xx to the profile read', '/auth/profile', 503, 'GET', 1],
      ['a 401 to a profile write', '/auth/profile', 401, 'PATCH', 1],
      ['a 401 to any other read', '/saved-shows', 401, 'GET', 1],
    ])('logs errors for %s: %s %i %s', async (_what, path, status, method, logged) => {
      vi.mocked(fetch).mockResolvedValue({
        ok: false,
        status,
        statusText: '',
        json: () => Promise.resolve({ message: 'no' }),
        headers: new Headers(),
      } as Response)
      const { apiRequest, API_BASE_URL } = await import('./api')
      const { authLogger } = await import('./utils/authLogger')
      const logError = vi.spyOn(authLogger, 'error').mockImplementation(() => {})

      await expect(apiRequest(`${API_BASE_URL}${path}`, { method })).rejects.toThrow('no')

      expect(logError).toHaveBeenCalledTimes(logged)
    })

    it('throws AuthError for 403 responses', async () => {
      const mockResponse = {
        ok: false,
        status: 403,
        statusText: 'Forbidden',
        json: () =>
          Promise.resolve({
            message: 'Access denied',
            error_code: 'UNAUTHORIZED',
          }),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect((error as Error).name).toBe('AuthError')
        expect((error as { code: string }).code).toBe('UNAUTHORIZED')
        expect((error as { status: number }).status).toBe(403)
      }
    })

    it('throws ApiError for non-auth error responses', async () => {
      const headers = new Headers()
      headers.set('X-Request-ID', 'req-500')

      const mockResponse = {
        ok: false,
        status: 500,
        statusText: 'Internal Server Error',
        json: () =>
          Promise.resolve({
            message: 'Database connection failed',
            error_code: 'DB_ERROR',
          }),
        headers,
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')
      const { isApiError } = await import('./errors')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect(isApiError(error)).toBe(true)
        expect((error as Error).message).toBe('Database connection failed')
        expect((error as { status: number }).status).toBe(500)
        expect((error as { requestId: string }).requestId).toBe('req-500')
        expect((error as { errorCode: string }).errorCode).toBe('DB_ERROR')
      }
    })

    it('throws an ApiError when the error body is the JSON value null', async () => {
      vi.mocked(fetch).mockResolvedValue({
        ok: false,
        status: 502,
        statusText: 'Bad Gateway',
        json: () => Promise.resolve(null),
        headers: new Headers(),
      } as Response)

      const { apiRequest } = await import('./api')

      await expect(apiRequest('/test')).rejects.toMatchObject({
        name: 'ApiError',
        status: 502,
        message: 'HTTP 502: Bad Gateway',
      })
    })

    // PSY-589: Retry-After surfacing for inline rate-limit countdown copy.
    it('exposes Retry-After seconds on the thrown error for 429 responses', async () => {
      const headers = new Headers()
      headers.set('Retry-After', '60')

      const mockResponse = {
        ok: false,
        status: 429,
        statusText: 'Too Many Requests',
        json: () =>
          Promise.resolve({
            detail: 'please wait 60 seconds between comments on the same entity',
          }),
        headers,
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect((error as { status: number }).status).toBe(429)
        expect((error as { retryAfter: number }).retryAfter).toBe(60)
      }
    })

    it('omits retryAfter when Retry-After is absent on 429', async () => {
      const mockResponse = {
        ok: false,
        status: 429,
        statusText: 'Too Many Requests',
        json: () => Promise.resolve({ detail: 'rate limited' }),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect((error as { status: number }).status).toBe(429)
        expect(
          (error as { retryAfter?: number }).retryAfter
        ).toBeUndefined()
      }
    })

    it('does not parse Retry-After on non-429 responses', async () => {
      const headers = new Headers()
      headers.set('Retry-After', '120') // some servers send this on 503

      const mockResponse = {
        ok: false,
        status: 503,
        statusText: 'Service Unavailable',
        json: () => Promise.resolve({ message: 'down' }),
        headers,
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect((error as { status: number }).status).toBe(503)
        expect(
          (error as { retryAfter?: number }).retryAfter
        ).toBeUndefined()
      }
    })

    // PSY-1912: client 429s were invisible in Sentry, so a rate-limited page
    // block looked exactly like one that loaded. Now that they are also
    // retried silently, the fetch boundary is the only place that sees EVERY
    // 429, including the ones that go on to recover.
    it('reports every 429 to Sentry with the endpoint scrubbed', async () => {
      const headers = new Headers()
      headers.set('Retry-After', '60')

      const mockResponse = {
        ok: false,
        status: 429,
        statusText: 'Too Many Requests',
        json: () => Promise.resolve({ detail: 'rate limited' }),
        headers,
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')

      await expect(
        apiRequest('/artists/4821/releases?limit=50&q=slayer')
      ).rejects.toThrow()

      expect(Sentry.addBreadcrumb).toHaveBeenCalledWith(
        expect.objectContaining({
          category: 'rate-limit',
          message: '429 /artists/:id/releases',
        })
      )
      expect(Sentry.captureMessage).toHaveBeenCalledWith(
        'Client rate limited (HTTP 429)',
        expect.objectContaining({
          level: 'warning',
          extra: expect.objectContaining({
            endpoint: '/artists/:id/releases',
            retryAfterSeconds: 60,
          }),
        })
      )
      // The query string carried a user-typed search term and never leaves.
      expect(
        JSON.stringify(vi.mocked(Sentry.captureMessage).mock.calls)
      ).not.toContain('slayer')
    })

    it('does not report a non-429 error as a rate limit', async () => {
      const mockResponse = {
        ok: false,
        status: 404,
        statusText: 'Not Found',
        json: () => Promise.resolve({ detail: 'nope' }),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')

      await expect(apiRequest('/artists/4821')).rejects.toThrow()

      // Scoped to the rate-limit signals rather than the whole Sentry
      // surface: api.ts reports other things (auth 5xx, auth network
      // failures) and adding to those must not fail this test.
      expect(Sentry.addBreadcrumb).not.toHaveBeenCalledWith(
        expect.objectContaining({ category: 'rate-limit' })
      )
      expect(Sentry.captureMessage).not.toHaveBeenCalledWith(
        'Client rate limited (HTTP 429)',
        expect.anything()
      )
    })

    it('handles JSON parse errors in error response', async () => {
      const mockResponse = {
        ok: false,
        status: 502,
        statusText: 'Bad Gateway',
        json: () => Promise.reject(new Error('Invalid JSON')),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as unknown as Response)

      const { apiRequest } = await import('./api')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect((error as Error).message).toBe('HTTP 502: Bad Gateway')
      }
    })

    it('extracts detail field from Huma-style errors', async () => {
      const mockResponse = {
        ok: false,
        status: 400,
        statusText: 'Bad Request',
        json: () =>
          Promise.resolve({
            detail: 'Validation failed: email is required',
          }),
        headers: new Headers(),
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as Response)

      const { apiRequest } = await import('./api')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect((error as Error).message).toBe(
          'Validation failed: email is required'
        )
      }
    })

    it('propagates fetch network errors of reads without reporting them', async () => {
      const networkError = new TypeError('fetch failed')
      vi.mocked(fetch).mockRejectedValueOnce(networkError)

      const { apiRequest } = await import('./api')

      await expect(apiRequest('/shows')).rejects.toThrow('fetch failed')
      expect(Sentry.captureException).not.toHaveBeenCalled()
    })

    it('reports a save that got no answer, and rethrows its error', async () => {
      const networkError = new TypeError('Load failed')
      vi.mocked(fetch).mockRejectedValueOnce(networkError)
      const { apiRequest, API_BASE_URL } = await import('./api')

      await expect(
        apiRequest(`${API_BASE_URL}/shows/12/report?x=1`, { method: 'POST' })
      ).rejects.toBe(networkError)
      expect(Sentry.captureException).toHaveBeenCalledExactlyOnceWith(
        networkError,
        expect.objectContaining({
          fingerprint: expect.arrayContaining(['POST', '/shows/:id/report']),
        })
      )
    })

    it('does not report a save its caller aborted', async () => {
      const abort = new DOMException('Aborted', 'AbortError')
      vi.mocked(fetch).mockRejectedValueOnce(abort)
      const { apiRequest } = await import('./api')

      await expect(
        apiRequest('/shows/12/report', { method: 'POST' })
      ).rejects.toBe(abort)
      expect(Sentry.captureException).not.toHaveBeenCalled()
    })

    // Auth-endpoint network failures additionally capture to Sentry with the
    // service:auth tag so backend-down incidents page on-call.
    it('captures network errors to Sentry for auth endpoints', async () => {
      const networkError = new TypeError('fetch failed')
      vi.mocked(fetch).mockRejectedValueOnce(networkError)

      const { apiRequest, API_BASE_URL } = await import('./api')

      await expect(
        apiRequest(`${API_BASE_URL}/auth/profile`)
      ).rejects.toThrow('fetch failed')
      expect(Sentry.captureException).toHaveBeenCalledWith(
        networkError,
        expect.objectContaining({
          level: 'error',
          tags: expect.objectContaining({
            service: 'auth',
            error_type: 'network_failure',
          }),
        })
      )
    })

    // PSY-842: success-path JSON parse failures are wrapped in the same
    // ApiError envelope as the error path so callers get status/requestId/
    // endpoint context instead of a bare SyntaxError leaking JSON.parse
    // internals to the UI.
    it('wraps JSON parse errors on 2xx responses in an ApiError', async () => {
      const parseError = new SyntaxError(
        'Unexpected token < in JSON at position 0'
      )
      const headers = new Headers()
      headers.set('X-Request-ID', 'req-parse-2xx')
      const mockResponse = {
        ok: true,
        status: 200,
        statusText: 'OK',
        json: () => Promise.reject(parseError),
        headers,
      }
      vi.mocked(fetch).mockResolvedValue(mockResponse as unknown as Response)

      const { apiRequest } = await import('./api')

      try {
        await apiRequest('/test')
        expect.fail('Should have thrown')
      } catch (error) {
        expect(error).toBeInstanceOf(Error)
        expect(error).not.toBeInstanceOf(SyntaxError)
        expect((error as { status: number }).status).toBe(200)
        expect((error as { statusText: string }).statusText).toBe('OK')
        expect((error as { requestId: string }).requestId).toBe('req-parse-2xx')
        expect((error as Error).message).toContain('Invalid JSON')
        expect((error as Error).message).toContain('/test')
        // Original parse error preserved as details for debuggability.
        expect((error as { details: unknown }).details).toBe(parseError)
      }
    })

    describe('an aborted request', () => {
      const abortBeforeResponse = (abort: unknown) =>
        vi.mocked(fetch).mockRejectedValue(abort)
      const abortDuringBody = (abort: unknown) =>
        vi.mocked(fetch).mockResolvedValue({
          ok: true,
          status: 200,
          headers: new Headers(),
          json: () => Promise.reject(abort),
        } as unknown as Response)

      it.each([
        ['before the response arrives', '/auth/register', abortBeforeResponse],
        ['while a successful body is read', '/auth/register', abortDuringBody],
        ['while a successful body is read', '/shows', abortDuringBody],
      ])('rejects %s on %s with the original AbortError, unreported', async (_stage, path, failWith) => {
        const abort = new DOMException('The operation was aborted.', 'AbortError')
        failWith(abort)
        const { apiRequest, API_BASE_URL } = await import('./api')
        const { authLogger } = await import('./utils/authLogger')
        const logError = vi.spyOn(authLogger, 'error').mockImplementation(() => {})

        await expect(
          apiRequest(`${API_BASE_URL}${path}`, { method: 'POST' })
        ).rejects.toBe(abort)
        expect(Sentry.captureException).not.toHaveBeenCalled()
        expect(logError).not.toHaveBeenCalled()
      })

      // fetch rejects with the signal's reason, whatever its name, once the
      // request's own signal aborts.
      const timedOutSignal = async () => {
        const signal = AbortSignal.timeout(1)
        await new Promise((resolve) =>
          signal.addEventListener('abort', resolve, { once: true })
        )
        return signal
      }
      const signalAbortedWithReason = () =>
        AbortSignal.abort(new Error('superseded by a newer request'))

      it.each([
        ['AbortSignal.timeout', 'before the response arrives', timedOutSignal, 'TimeoutError', abortBeforeResponse],
        ['AbortSignal.timeout', 'while a successful body is read', timedOutSignal, 'TimeoutError', abortDuringBody],
        ['abort(reason)', 'before the response arrives', signalAbortedWithReason, 'Error', abortBeforeResponse],
        ['abort(reason)', 'while a successful body is read', signalAbortedWithReason, 'Error', abortDuringBody],
      ])('rejects a signal aborted by %s %s with its original reason, unreported', async (_how, _stage, abortedSignal, reasonName, failWith) => {
        const signal = await abortedSignal()
        expect(signal.reason).toHaveProperty('name', reasonName)
        failWith(signal.reason)
        const { apiRequest, API_BASE_URL } = await import('./api')
        const { authLogger } = await import('./utils/authLogger')
        const logError = vi.spyOn(authLogger, 'error').mockImplementation(() => {})

        await expect(
          apiRequest(`${API_BASE_URL}/auth/register`, { method: 'POST', signal })
        ).rejects.toBe(signal.reason)
        expect(Sentry.captureException).not.toHaveBeenCalled()
        expect(logError).not.toHaveBeenCalled()
      })

      it('rejects any failure thrown once its signal has aborted as it is, unreported', async () => {
        const unrelated = new SyntaxError('Unexpected end of JSON input')
        abortDuringBody(unrelated)
        const { apiRequest, API_BASE_URL } = await import('./api')
        const { authLogger } = await import('./utils/authLogger')
        const logError = vi.spyOn(authLogger, 'error').mockImplementation(() => {})

        await expect(
          apiRequest(`${API_BASE_URL}/auth/register`, {
            method: 'POST',
            signal: AbortSignal.abort(),
          })
        ).rejects.toBe(unrelated)
        expect(logError).not.toHaveBeenCalled()
      })

      describe('a TimeoutError while the signal has not aborted', () => {
        const timeout = () =>
          new DOMException('The operation timed out.', 'TimeoutError')

        it('is reported as a network failure on an auth endpoint', async () => {
          const error = timeout()
          abortBeforeResponse(error)
          const { apiRequest, API_BASE_URL } = await import('./api')

          await expect(
            apiRequest(`${API_BASE_URL}/auth/register`, {
              method: 'POST',
              signal: new AbortController().signal,
            })
          ).rejects.toBe(error)
          expect(Sentry.captureException).toHaveBeenCalledWith(
            error,
            expect.objectContaining({
              tags: expect.objectContaining({ error_type: 'network_failure' }),
            })
          )
        })

        it('is wrapped in an ApiError while a successful body is read', async () => {
          const error = timeout()
          abortDuringBody(error)
          const { apiRequest, API_BASE_URL } = await import('./api')
          const { authLogger } = await import('./utils/authLogger')
          const logError = vi.spyOn(authLogger, 'error').mockImplementation(() => {})

          await expect(
            apiRequest(`${API_BASE_URL}/shows`, {
              signal: new AbortController().signal,
            })
          ).rejects.toMatchObject({ name: 'ApiError', status: 200, details: error })
          expect(logError).toHaveBeenCalledWith(
            'API response parse failed',
            expect.anything(),
            expect.anything(),
            undefined
          )
        })
      })

      it('keeps an error response its status when its body read aborts', async () => {
        vi.mocked(fetch).mockResolvedValue({
          ok: false,
          status: 503,
          statusText: 'Service Unavailable',
          headers: new Headers(),
          json: () =>
            Promise.reject(
              new DOMException('The operation was aborted.', 'AbortError')
            ),
        } as unknown as Response)
        const { apiRequest, API_BASE_URL } = await import('./api')
        const { authLogger } = await import('./utils/authLogger')
        vi.spyOn(authLogger, 'error').mockImplementation(() => {})

        await expect(
          apiRequest(`${API_BASE_URL}/auth/register`, { method: 'POST' })
        ).rejects.toMatchObject({ status: 503 })
        expect(Sentry.captureMessage).toHaveBeenCalledWith(
          'Auth service error: 503',
          expect.anything()
        )
      })
    })
  })

  describe('getEnvironmentInfo', () => {
    it('returns environment information', async () => {
      const { getEnvironmentInfo, API_BASE_URL } = await import('./api')

      const info = getEnvironmentInfo()

      expect(info.apiBaseUrl).toBe(API_BASE_URL)
      expect(info.environment).toBe(process.env.NODE_ENV)
      expect(typeof info.isDevelopment).toBe('boolean')
      expect(typeof info.isProduction).toBe('boolean')
    })
  })

  describe('getRequestIdFromError', () => {
    it('extracts requestId from AuthError', async () => {
      const { getRequestIdFromError } = await import('./api')

      const error = new AuthError('Test', AuthErrorCode.UNKNOWN, {
        requestId: 'auth-req-id',
      })

      expect(getRequestIdFromError(error)).toBe('auth-req-id')
    })

    it('extracts requestId from ApiError-like object', async () => {
      const { getRequestIdFromError } = await import('./api')

      const error = Object.assign(new Error('Test'), {
        requestId: 'api-req-id',
      })

      expect(getRequestIdFromError(error)).toBe('api-req-id')
    })

    it('returns undefined for regular Error', async () => {
      const { getRequestIdFromError } = await import('./api')

      const error = new Error('Test')

      expect(getRequestIdFromError(error)).toBeUndefined()
    })

    it('returns undefined for null', async () => {
      const { getRequestIdFromError } = await import('./api')

      expect(getRequestIdFromError(null)).toBeUndefined()
    })

    it('returns undefined for undefined', async () => {
      const { getRequestIdFromError } = await import('./api')

      expect(getRequestIdFromError(undefined)).toBeUndefined()
    })
  })

  describe('isConflictError', () => {
    it('recognises an error carrying status 409', async () => {
      const { isConflictError } = await import('./api')

      const error: Error & { status?: number } = new Error('Conflict')
      error.status = 409

      expect(isConflictError(error)).toBe(true)
    })

    it('rejects a different status', async () => {
      const { isConflictError } = await import('./api')

      const error: Error & { status?: number } = new Error('Unprocessable')
      error.status = 422

      expect(isConflictError(error)).toBe(false)
    })

    it('rejects a plain error, null and undefined', async () => {
      const { isConflictError } = await import('./api')

      expect(isConflictError(new Error('Test'))).toBe(false)
      expect(isConflictError(null)).toBe(false)
      expect(isConflictError(undefined)).toBe(false)
    })
  })
})
