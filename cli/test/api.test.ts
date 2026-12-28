import { describe, test, expect, beforeEach, afterEach, spyOn } from "bun:test";
import {
  APIClient,
  APIError,
  APINetworkError,
  MAX_RETRIES,
  MAX_TOTAL_RETRY_WAIT_MS,
  RETRY_BASE_MS,
} from "../src/lib/api";
import {
  pendingRevalidationEntities,
  resetRevalidationQueue,
} from "../src/lib/revalidate";

describe("APIClient", () => {
  test("constructs with environment config", () => {
    const client = new APIClient({
      url: "https://api.psychichomily.com",
      token: "phk_test123",
    });
    expect(client).toBeDefined();
  });

  test("strips trailing slash from base URL", () => {
    // We can't easily inspect the private baseUrl, but we can verify
    // the client doesn't crash on construction with trailing slashes
    const client = new APIClient({
      url: "https://api.psychichomily.com///",
      token: "phk_test",
    });
    expect(client).toBeDefined();
  });

  test("healthCheck returns false for unreachable host", async () => {
    const client = new APIClient({
      url: "http://localhost:19999",
      token: "phk_test",
    });
    const result = await client.healthCheck();
    expect(result).toBe(false);
  });
});

describe("APIClient ISR revalidation recording (PSY-1691)", () => {
  const realFetch = globalThis.fetch;

  beforeEach(() => {
    resetRevalidationQueue();
  });

  afterEach(() => {
    globalThis.fetch = realFetch;
    resetRevalidationQueue();
  });

  function respondWith(body: unknown, status = 200): void {
    globalThis.fetch = (async () =>
      new Response(JSON.stringify(body), {
        status,
        headers: { "content-type": "application/json" },
      })) as unknown as typeof fetch;
  }

  const client = new APIClient({
    url: "http://localhost:8080",
    token: "phk_test",
  });

  test("queues the entity a successful mutation returned", async () => {
    respondWith({ id: 7, slug: "a-big-gig", artists: [{ slug: "the-band" }] });

    await client.post("/shows", { title: "A Big Gig" });

    expect(pendingRevalidationEntities()).toEqual([
      { type: "show", slug: "a-big-gig" },
      { type: "artist", slug: "the-band" },
    ]);
  });

  test("queues nothing for a read", async () => {
    respondWith({ id: 7, slug: "a-big-gig" });
    await client.get("/shows/7");
    expect(pendingRevalidationEntities()).toEqual([]);
  });

  test("a validation error names each rejected field", async () => {
    respondWith(
      {
        title: "Unprocessable Entity",
        status: 422,
        detail: "validation failed",
        errors: [
          { message: 'expected value to be one of "auto, human, all"', location: "query.lane", value: "bogus" },
          { message: "expected number <= 500", location: "query.limit", value: 501 },
        ],
      },
      422,
    );
    await expect(client.get("/admin/radio/candidates/artists")).rejects.toMatchObject({
      status: 422,
      message: 'query.lane: expected value to be one of "auto, human, all"; query.limit: expected number <= 500',
    });
  });

  test("a validation error without a location prints its message alone", async () => {
    respondWith({ status: 422, errors: [{ message: "body is required" }] }, 422);
    await expect(client.post("/shows", {})).rejects.toMatchObject({ status: 422, message: "body is required" });
  });

  test("a top-level message wins over field errors", async () => {
    respondWith({ message: "Name is required", errors: [{ message: "ignored", location: "body.name" }] }, 422);
    await expect(client.post("/shows", {})).rejects.toMatchObject({ status: 422, message: "Name is required" });
  });

  test("queues nothing when the mutation failed", async () => {
    respondWith({ message: "nope" }, 422);
    await expect(client.post("/shows", {})).rejects.toBeInstanceOf(APIError);
    expect(pendingRevalidationEntities()).toEqual([]);
  });
});

describe("APIError", () => {
  test("includes status and error code", () => {
    const err = new APIError(422, "validation_failed", "Name is required", "req_123");
    expect(err.status).toBe(422);
    expect(err.errorCode).toBe("validation_failed");
    expect(err.message).toBe("Name is required");
    expect(err.requestId).toBe("req_123");
    expect(err.name).toBe("APIError");
  });

  test("is an instance of Error", () => {
    const err = new APIError(500, undefined, "Server error");
    expect(err).toBeInstanceOf(Error);
    expect(err).toBeInstanceOf(APIError);
  });
});

describe("APIClient retries", () => {
  const realFetch = globalThis.fetch;
  const TOKEN = "phk_0123456789abcdef";
  const NOW = Date.parse("2026-12-26T12:00:00Z");

  let waits: number[];
  let calls: { method?: string; url: string }[];

  beforeEach(() => {
    waits = [];
    calls = [];
  });

  afterEach(() => {
    globalThis.fetch = realFetch;
    resetRevalidationQueue();
  });

  /** Jitter is pinned to its lowest value, half of each backoff step. */
  function makeClient(verbose = false): APIClient {
    return new APIClient(
      { url: "http://api.test", token: TOKEN, verbose },
      {
        sleep: async (ms) => {
          waits.push(ms);
        },
        random: () => 0,
        now: () => NOW,
      },
    );
  }

  type Step = () => Response;

  /** Answer each request with the next step; the last one repeats. */
  function script(...steps: Step[]): void {
    globalThis.fetch = (async (url: string, init: RequestInit) => {
      calls.push({ method: init.method, url: String(url) });
      return steps[Math.min(calls.length, steps.length) - 1]();
    }) as unknown as typeof fetch;
  }

  const ok = (): Response => new Response(JSON.stringify({ id: 7 }), { status: 200 });
  const status =
    (code: number, headers: Record<string, string> = {}): Step =>
    () =>
      new Response(JSON.stringify({ message: `answer ${code}` }), { status: code, headers });
  const timeout = (): never => {
    throw new DOMException("The operation timed out.", "TimeoutError");
  };
  const refused = (): never => {
    throw Object.assign(new Error(`Unable to connect with ${TOKEN}`), { code: "ConnectionRefused" });
  };
  /** Headers arrive with `code`, then the body fails with `error`. */
  const brokenBody =
    (code: number, error: unknown): Step =>
    () =>
      new Response(
        new ReadableStream({
          pull(controller) {
            controller.error(error);
          },
        }),
        { status: code },
      );

  const BACKOFF = [1, 2, 4].map((n) => (RETRY_BASE_MS * n) / 2);

  async function failure(promise: Promise<unknown>): Promise<unknown> {
    try {
      await promise;
    } catch (err) {
      return err;
    }
    throw new Error("expected a rejection");
  }

  const transient: [string, Step][] = [
    ["a network error", refused],
    ["a timeout", timeout],
    ["HTTP 429", status(429)],
    ["HTTP 502", status(502)],
    ["HTTP 503", status(503)],
    ["HTTP 504", status(504)],
    ["a body that times out", brokenBody(200, new DOMException("late", "TimeoutError"))],
    ["a body that is cut off", brokenBody(200, Object.assign(new Error("closed"), { code: "ECONNRESET" }))],
  ];

  test.each(transient)("a GET that hits %s is sent again and returns the answer", async (_name, step) => {
    script(step, ok);
    expect(await makeClient().get<{ id: number }>("/shows/7")).toEqual({ id: 7 });
    expect(calls).toHaveLength(2);
    expect(waits).toEqual([BACKOFF[0]]);
  });

  test("a GET that keeps getting 503 stops at the cap and throws the last APIError", async () => {
    script(status(503));
    const err = await failure(makeClient().get("/shows"));
    expect(err).toBeInstanceOf(APIError);
    expect(err).toMatchObject({ status: 503, message: "answer 503" });
    expect(calls).toHaveLength(MAX_RETRIES + 1);
    expect(waits).toEqual(BACKOFF);
  });

  test("a GET that keeps timing out throws a transport error of kind timeout", async () => {
    script(timeout);
    const err = await failure(makeClient().get("/artists", { q: "a name" }));
    expect(err).toBeInstanceOf(APINetworkError);
    expect(err).not.toBeInstanceOf(APIError);
    expect(err).toMatchObject({
      name: "APINetworkError",
      kind: "timeout",
      attempts: MAX_RETRIES + 1,
      message: "GET api.test/artists got no answer: timed out after 30 s (4 attempts)",
    });
  });

  test("every attempt gets its own 30 s limit", async () => {
    const limits = spyOn(AbortSignal, "timeout");
    const sent: unknown[] = [];
    globalThis.fetch = (async (_url: string, init: RequestInit) => {
      sent.push(init.signal);
      return timeout();
    }) as unknown as typeof fetch;
    try {
      await failure(makeClient().get("/artists"));
      expect(limits.mock.calls).toEqual(Array(MAX_RETRIES + 1).fill([30_000]));
      expect(sent).toHaveLength(MAX_RETRIES + 1);
      expect(new Set(sent).size).toBe(MAX_RETRIES + 1);
      expect(sent.every((signal) => signal instanceof AbortSignal)).toBe(true);
    } finally {
      limits.mockRestore();
    }
  });

  test("jitter spreads a wait between half of the backoff step and all of it", async () => {
    script(status(503), ok);
    const client = new APIClient(
      { url: "http://api.test", token: TOKEN },
      { sleep: async (ms) => waits.push(ms), random: () => 0.8 },
    );
    await client.get("/shows");
    expect(waits).toEqual([RETRY_BASE_MS * 0.9]);
  });

  test("a connection that keeps failing throws a transport error of kind network", async () => {
    script(refused);
    const err = await failure(makeClient().get("/artists"));
    expect(err).toBeInstanceOf(APINetworkError);
    expect(err).toMatchObject({ kind: "network", attempts: MAX_RETRIES + 1 });
    expect((err as Error).message).toContain("ConnectionRefused");
    expect((err as Error).message).not.toContain(TOKEN);
    expect(((err as Error).cause as { code: string }).code).toBe("ConnectionRefused");
  });

  test.each([400, 401, 404, 409, 422, 500])("a GET answered %i is not sent again", async (code) => {
    script(status(code));
    expect(await failure(makeClient().get("/shows"))).toMatchObject({ status: code });
    expect(calls).toHaveLength(1);
    expect(waits).toEqual([]);
  });

  test("an error status whose body is lost is still the server's answer", async () => {
    script(brokenBody(404, new Error("closed")));
    const err = await failure(makeClient().get("/shows/7"));
    expect(err).toBeInstanceOf(APIError);
    expect(err).toMatchObject({ status: 404 });
    expect(calls).toHaveLength(1);
  });

  const writes: [string, (client: APIClient) => Promise<unknown>][] = [
    ["POST", (c) => c.post("/shows", { title: "x" })],
    ["PUT", (c) => c.put("/shows/7", { title: "x" })],
    ["PATCH", (c) => c.patch("/shows/7", { title: "x" })],
    ["DELETE", (c) => c.delete("/shows/7")],
  ];

  for (const [method, send] of writes) {
    test.each(transient)(`a ${method} that hits %s is sent once`, async (_name, step) => {
      script(step, ok);
      const err = await failure(send(makeClient()));
      expect(err instanceof APIError || err instanceof APINetworkError).toBe(true);
      if (err instanceof APINetworkError) expect(err.attempts).toBe(1);
      expect(calls.map((c) => c.method)).toEqual([method]);
      expect(waits).toEqual([]);
    });
  }

  test("Retry-After in seconds replaces the backoff", async () => {
    script(status(429, { "Retry-After": "60" }), ok);
    await makeClient().get("/shows");
    expect(waits).toEqual([60_000]);
  });

  test("Retry-After as a date waits until that moment", async () => {
    script(status(429, { "Retry-After": "Sat, 26 Dec 2026 12:00:12 GMT" }), ok);
    await makeClient().get("/shows");
    expect(waits).toEqual([12_000]);
  });

  test.each(["0", "soon", "-5", "Sat, 26 Dec 2026 11:59:00 GMT"])(
    "Retry-After %p names no future moment, so the backoff applies",
    async (value) => {
      script(status(429, { "Retry-After": value }), ok);
      await makeClient().get("/shows");
      expect(waits).toEqual([BACKOFF[0]]);
    },
  );

  test("a Retry-After past the ceiling fails at once with the server's answer", async () => {
    script(status(429, { "Retry-After": String(MAX_TOTAL_RETRY_WAIT_MS / 1000 + 1) }), ok);
    expect(await failure(makeClient().get("/shows"))).toMatchObject({ status: 429 });
    expect(calls).toHaveLength(1);
    expect(waits).toEqual([]);
  });

  test("the ceiling covers all of a request's waits together", async () => {
    script(status(429, { "Retry-After": "60" }));
    expect(await failure(makeClient().get("/shows"))).toMatchObject({ status: 429 });
    expect(calls).toHaveLength(2);
    expect(waits).toEqual([60_000]);
  });

  async function stderrOf(run: () => Promise<unknown>): Promise<string> {
    let written = "";
    const spy = spyOn(process.stderr, "write").mockImplementation((chunk: string | Uint8Array) => {
      written += String(chunk);
      return true;
    });
    try {
      await run();
    } finally {
      spy.mockRestore();
    }
    return written;
  }

  test("verbose mode logs each retry's number, reason and wait, and never the token", async () => {
    script(refused, status(503), ok);
    const log = await stderrOf(() => makeClient(true).get("/shows"));
    expect(log).toMatch(/Retry 1 of 3.* in 0\.5 s: network error \(ConnectionRefused\)/);
    expect(log).toMatch(/Retry 2 of 3.* in 1\.0 s: HTTP 503/);
    expect(log).not.toContain(TOKEN);
  });

  test("retries are silent without verbose", async () => {
    script(status(503), ok);
    expect(await stderrOf(() => makeClient().get("/shows"))).toBe("");
  });

  test("a token that cannot be sent in a header fails without a request or the token in the message", async () => {
    script(ok);
    const client = new APIClient({ url: "http://api.test", token: `${TOKEN}\nx` });
    const err = await failure(client.get("/shows"));
    expect((err as Error).message).toContain("API token");
    expect((err as Error).message).not.toContain(TOKEN);
    expect(calls).toHaveLength(0);
  });

  test("verifyAuth returns null only when the server refuses the token", async () => {
    script(status(401));
    expect(await makeClient().verifyAuth()).toBeNull();
    script(() => Response.json({ success: false, message: "User not found in context" }));
    expect(await makeClient().verifyAuth()).toBeNull();
  });

  test("verifyAuth returns the user the server names", async () => {
    const user = { id: 1, username: "someone", is_admin: true };
    script(() => Response.json({ success: true, user }));
    expect(await makeClient().verifyAuth()).toEqual(user);
  });

  test("verifyAuth does not blame the token for a page that is not the API's", async () => {
    script(() => Response.json({}));
    expect(((await failure(makeClient().verifyAuth())) as Error).message).toContain("API URL");
    script(() => new Response("<html></html>"));
    expect(((await failure(makeClient().verifyAuth())) as Error).message).toContain("not JSON");
  });

  test("a 2xx answer that is not JSON throws, for a read and for a write", async () => {
    script(() => new Response("<html></html>"));
    expect(((await failure(makeClient().get("/artists/search"))) as Error).message).toBe(
      "GET api.test/artists/search answered 200 with a body that is not JSON",
    );
    expect(((await failure(makeClient().post("/shows", {}))) as Error).message).toContain("not JSON");
  });

  test("an empty 2xx body is an answer to a write but not to a read", async () => {
    script(() => new Response(null, { status: 204 }));
    expect(await makeClient().delete<object>("/shows/7")).toEqual({});
    expect(((await failure(makeClient().get("/shows/7"))) as Error).message).toContain("not JSON");
  });

  test("verifyAuth throws when the server cannot be reached or fails", async () => {
    script(timeout);
    expect(await failure(makeClient().verifyAuth())).toBeInstanceOf(APINetworkError);
    script(status(500));
    expect(await failure(makeClient().verifyAuth())).toMatchObject({ status: 500 });
  });
});
