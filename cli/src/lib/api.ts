import type { EnvironmentConfig } from "./types";
import { dim, gray, cyan, yellow } from "./ansi";
import { recordMutationResponse } from "./revalidate";

/**
 * A JSON.parse reviver. The optional third argument carries the source text of
 * a primitive, which lets a reviver keep a number's exact digits.
 */
export type JSONReviver = (key: string, value: unknown, context?: { source?: string }) => unknown;

export class APIError extends Error {
  constructor(
    public status: number,
    public errorCode: string | undefined,
    message: string,
    public requestId?: string,
  ) {
    super(message);
    this.name = "APIError";
  }
}

/** `timeout`: no complete answer within the time limit. `network`: the connection failed. */
export type TransportFailureKind = "timeout" | "network";

/**
 * The request got no complete answer, as opposed to APIError, which carries an
 * HTTP error status. After a write this does NOT mean the write was refused: it
 * may have been applied and only its answer lost. An APIError with 502, 503 or
 * 504 leaves the same doubt, because a gateway can send it after passing the
 * write on.
 */
export class APINetworkError extends Error {
  constructor(
    public kind: TransportFailureKind,
    message: string,
    /** Requests sent, the first one included. */
    public attempts: number,
    options?: { cause?: unknown },
  ) {
    super(message, options);
    this.name = "APINetworkError";
  }
}

const REQUEST_TIMEOUT_MS = 30_000;

/** Retries after the first attempt, GET only. */
export const MAX_RETRIES = 3;

/** The first backoff step; each later one doubles. */
export const RETRY_BASE_MS = 1_000;

/**
 * Ceiling on one request's waits between attempts, added together. The time
 * the attempts themselves take is not counted. It must stay above the public
 * read limiter's 60 s Retry-After, or a 429 from it is never retried.
 */
export const MAX_TOTAL_RETRY_WAIT_MS = 90_000;

/** Statuses that say the server or its gateway was briefly unable to answer. */
const RETRYABLE_STATUSES = new Set([429, 502, 503, 504]);

/** What the retry loop takes from outside, so tests need no real time. */
export interface APIClientOptions {
  sleep?: (ms: number) => Promise<unknown>;
  /** A number in [0, 1), as Math.random returns. */
  random?: () => number;
  /** Epoch milliseconds, as Date.now returns. */
  now?: () => number;
}

/**
 * The wait a Retry-After header asks for, in milliseconds, from either of its
 * forms (whole seconds or an HTTP date). Null when it is absent, unreadable,
 * or names no future moment.
 */
function parseRetryAfter(header: string | null, now: number): number | null {
  const value = header?.trim();
  if (!value) return null;
  const ms = /^\d+$/.test(value) ? Number(value) * 1000 : Date.parse(value) - now;
  return ms > 0 ? ms : null;
}

/** One attempt's outcome: an answer with a status, or a transport failure. */
type AttemptOutcome =
  | { answered: true; response: Response; text: string }
  | { answered: false; kind: TransportFailureKind; reason: string; cause: unknown };

/** API client for the Psychic Homily backend. */
export class APIClient {
  private baseUrl: string;
  private token: string;
  private verbose: boolean;
  private sleep: (ms: number) => Promise<unknown>;
  private random: () => number;
  private now: () => number;

  constructor(env: EnvironmentConfig, options: APIClientOptions = {}) {
    this.sleep = options.sleep ?? ((ms) => Bun.sleep(ms));
    this.random = options.random ?? Math.random;
    this.now = options.now ?? Date.now;
    // Strip trailing slash
    this.baseUrl = env.url.replace(/\/+$/, "");
    this.token = env.token;
    this.verbose = env.verbose ?? false;
  }

  /** Make an authenticated GET request, retrying transient failures. */
  async get<T>(path: string, params?: Record<string, string>, reviver?: JSONReviver): Promise<T> {
    const url = this.buildUrl(path, params);
    return this.request<T>("GET", url, undefined, reviver);
  }

  /** Make an authenticated POST request. */
  async post<T>(path: string, body?: unknown): Promise<T> {
    const url = this.buildUrl(path);
    return this.request<T>("POST", url, body);
  }

  /** Make an authenticated PUT request. */
  async put<T>(path: string, body?: unknown): Promise<T> {
    const url = this.buildUrl(path);
    return this.request<T>("PUT", url, body);
  }

  /** Make an authenticated PATCH request. */
  async patch<T>(path: string, body?: unknown): Promise<T> {
    const url = this.buildUrl(path);
    return this.request<T>("PATCH", url, body);
  }

  /** Make an authenticated DELETE request. */
  async delete<T>(path: string): Promise<T> {
    const url = this.buildUrl(path);
    return this.request<T>("DELETE", url);
  }

  /**
   * Test the API connection by hitting the health endpoint. Sent once, never
   * retried: it reports whether the API answers now.
   */
  async healthCheck(): Promise<boolean> {
    try {
      const url = this.buildUrl("/health");
      const response = await fetch(url, {
        method: "GET",
        headers: { "User-Agent": "ph-cli/0.1.0" },
        signal: AbortSignal.timeout(10_000),
      });
      return response.ok;
    } catch {
      return false;
    }
  }

  /**
   * Fetch the token's user. Null means the server refused the token, with a 401
   * or an explicit `success: false`; anything else throws, because it says
   * nothing about the token.
   */
  async verifyAuth(): Promise<{ id: number; username: string; is_admin: boolean } | null> {
    try {
      const result = await this.get<{
        success?: boolean;
        user?: { id: number; username: string; is_admin: boolean };
      }>("/auth/profile");
      if (result.success && result.user) {
        return result.user;
      }
      if (result.success === false) return null;
      throw new Error("The API answered the profile request without a user. Is the API URL right?");
    } catch (err) {
      if (err instanceof APIError && err.status === 401) return null;
      throw err;
    }
  }

  private buildUrl(path: string, params?: Record<string, string>): string {
    const url = new URL(path, this.baseUrl);
    if (params) {
      for (const [key, value] of Object.entries(params)) {
        if (value) url.searchParams.set(key, value);
      }
    }
    return url.toString();
  }

  private logVerbose(text: string): void {
    process.stderr.write(text);
  }

  private logRequest(method: string, url: string, headers: Record<string, string>, body?: unknown): void {
    if (!this.verbose) return;

    this.logVerbose(`\n${dim("───── Request ─────")}\n`);
    this.logVerbose(`${cyan(method)} ${url}\n`);

    this.logVerbose(`${gray("Headers:")}\n`);
    for (const [key, value] of Object.entries(headers)) {
      const displayValue = key === "Authorization" ? `Bearer ${this.token.slice(0, 8)}...` : value;
      this.logVerbose(`  ${dim(key + ":")} ${displayValue}\n`);
    }

    if (body !== undefined) {
      this.logVerbose(`${gray("Body:")}\n`);
      try {
        this.logVerbose(`${JSON.stringify(body, null, 2)}\n`);
      } catch {
        this.logVerbose(`  ${dim("(unable to serialize body)")}\n`);
      }
    }
  }

  private logResponse(status: number, statusText: string, headers: Headers, body: string): void {
    if (!this.verbose) return;

    this.logVerbose(`\n${dim("───── Response ─────")}\n`);

    const statusColor = status >= 400 ? yellow : cyan;
    this.logVerbose(`${statusColor(`${status} ${statusText}`)}\n`);

    this.logVerbose(`${gray("Headers:")}\n`);
    headers.forEach((value, key) => {
      this.logVerbose(`  ${dim(key + ":")} ${value}\n`);
    });

    if (body) {
      this.logVerbose(`${gray("Body:")}\n`);
      try {
        const parsed = JSON.parse(body);
        this.logVerbose(`${JSON.stringify(parsed, null, 2)}\n`);
      } catch {
        // Not JSON — print raw (truncated if very long)
        const maxLen = 2000;
        const truncated = body.length > maxLen ? body.slice(0, maxLen) + `\n${dim(`... (${body.length - maxLen} more bytes)`)}` : body;
        this.logVerbose(`${truncated}\n`);
      }
    }

    this.logVerbose(`${dim("────────────────────")}\n`);
  }

  /**
   * Send a request and return the server's answer, whatever its status.
   * Only a GET is ever sent twice: a write whose answer was lost may still
   * have been applied.
   */
  private async send(
    method: string,
    url: string,
    init: RequestInit,
  ): Promise<{ response: Response; text: string }> {
    const maxRetries = method === "GET" ? MAX_RETRIES : 0;
    let waited = 0;

    for (let attempt = 1; ; attempt++) {
      const outcome = await this.attempt(url, init);
      const retryable = !outcome.answered || RETRYABLE_STATUSES.has(outcome.response.status);

      if (retryable && attempt <= maxRetries) {
        const wait = this.retryWait(attempt, outcome);
        // A wait that does not fit ends the retries. Cutting it short would
        // only send a request the server has already said it will refuse.
        if (waited + wait <= MAX_TOTAL_RETRY_WAIT_MS) {
          const reason = outcome.answered ? `HTTP ${outcome.response.status}` : outcome.reason;
          this.logRetry(attempt, reason, wait);
          await this.sleep(wait);
          waited += wait;
          continue;
        }
      }

      if (outcome.answered) return outcome;

      const { host, pathname } = new URL(url);
      const tries = attempt === 1 ? "" : ` (${attempt} attempts)`;
      throw new APINetworkError(
        outcome.kind,
        `${method} ${host}${pathname} got no answer: ${outcome.reason}${tries}`,
        attempt,
        { cause: outcome.cause },
      );
    }
  }

  /** Send once and read the whole body, both under one time limit. */
  private async attempt(url: string, init: RequestInit): Promise<AttemptOutcome> {
    const signal = AbortSignal.timeout(REQUEST_TIMEOUT_MS);
    let response: Response | undefined;
    let text = "";
    try {
      response = await fetch(url, { ...init, signal });
      text = await response.text();
    } catch (cause) {
      // An error status is an answer on its own; only its details were lost.
      if (!response || response.ok) return { answered: false, cause, ...this.describeFailure(signal, cause) };
    }
    this.logResponse(response.status, response.statusText, response.headers, text);
    return { answered: true, response, text };
  }

  private describeFailure(signal: AbortSignal, cause: unknown): { kind: TransportFailureKind; reason: string } {
    if (signal.aborted || (cause instanceof Error && cause.name === "TimeoutError")) {
      return { kind: "timeout", reason: `timed out after ${REQUEST_TIMEOUT_MS / 1000} s` };
    }
    // The code only: an error's message can quote the request.
    const code = (cause as { code?: unknown } | null)?.code;
    return { kind: "network", reason: typeof code === "string" ? `network error (${code})` : "network error" };
  }

  /** The wait before retry number `retry`: what the server asked for, else backoff. */
  private retryWait(retry: number, outcome: AttemptOutcome): number {
    const asked = outcome.answered
      ? parseRetryAfter(outcome.response.headers.get("retry-after"), this.now())
      : null;
    if (asked !== null) return asked;
    // Between half the step and all of it, so that clients which failed
    // together do not come back together.
    const step = RETRY_BASE_MS * 2 ** (retry - 1);
    return Math.round(step / 2 + this.random() * (step / 2));
  }

  private logRetry(retry: number, reason: string, waitMs: number): void {
    if (!this.verbose) return;
    this.logVerbose(`${yellow(`Retry ${retry} of ${MAX_RETRIES}`)} in ${(waitMs / 1000).toFixed(1)} s: ${reason}\n`);
  }

  private async request<T>(
    method: string,
    url: string,
    body?: unknown,
    reviver?: JSONReviver,
  ): Promise<T> {
    const headers: Record<string, string> = {
      Authorization: `Bearer ${this.token}`,
      "User-Agent": "ph-cli/0.1.0",
    };

    if (body !== undefined) {
      headers["Content-Type"] = "application/json";
    }

    // Checked here because fetch reports a bad header value as if the request
    // had failed, in a message that quotes the token.
    try {
      new Headers(headers);
    } catch {
      throw new Error("The API token contains characters that cannot be sent in a request header.");
    }

    this.logRequest(method, url, headers, body);

    const { response, text } = await this.send(method, url, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });

    if (!response.ok) {
      let message = `HTTP ${response.status}: ${response.statusText}`;
      let errorCode: string | undefined;
      let requestId: string | undefined;

      try {
        const parsed = JSON.parse(text);
        if (parsed.message) {
          message = parsed.message;
        } else if (Array.isArray(parsed.errors) && parsed.errors.length > 0) {
          // Huma's validation body: one entry per rejected field.
          message = parsed.errors
            .map((e: { location?: string; message?: string }) =>
              e.location ? `${e.location}: ${e.message}` : String(e.message),
            )
            .join("; ");
        }
        errorCode =
          parsed.error_code ??
          (Array.isArray(parsed.errors)
            ? parsed.errors.find(
                (e: { value?: { code?: unknown } }) => typeof e?.value?.code === "string",
              )?.value?.code
            : undefined);
        requestId = parsed.request_id;
      } catch {
        // Use the raw status text
      }

      throw new APIError(response.status, errorCode, message, requestId);
    }

    // A write may answer with no body at all.
    if (!text && method !== "GET") return {} as T;

    let parsed: T;
    try {
      parsed = JSON.parse(text, reviver) as T;
    } catch {
      // Returning an empty object would read as "no matches" to a lookup and
      // as a created entity with no ID to a write.
      const { host, pathname } = new URL(url);
      throw new Error(`${method} ${host}${pathname} answered ${response.status} with a body that is not JSON`);
    }

    // Single choke point for ISR revalidation (PSY-1691): the CLI writes
    // straight to the Go API, bypassing the frontend proxy that normally
    // revalidates cached pages after a mutation, which leaves the change
    // invisible for up to the page's revalidate window. Queue-only — the batch
    // is POSTed once at the end of the run. See lib/revalidate.ts.
    this.recordForRevalidation(method, url, parsed);

    return parsed;
  }

  /** Never throws: revalidation bookkeeping must not fail an API call. */
  private recordForRevalidation(
    method: string,
    url: string,
    body: unknown,
  ): void {
    try {
      recordMutationResponse(method, new URL(url).pathname, body);
    } catch {
      // Ignore — a malformed URL or unexpected body shape only costs us a
      // revalidation, and the write itself already succeeded.
    }
  }
}
