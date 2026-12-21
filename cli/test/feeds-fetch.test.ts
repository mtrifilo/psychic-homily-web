import { describe, test, expect } from "bun:test";
import {
  assertFetchableUrl,
  createFeedFetcher,
  isLoopbackAddress,
  isPublicAddress,
  MAX_FEED_BYTES,
  shareFeedFetches,
} from "../src/lib/feeds/fetchFeed";
import { FeedError, type FeedFetcher } from "../src/lib/feeds/types";

const publicDns = async () => ["93.184.216.34"];

describe("isPublicAddress", () => {
  test("refuses loopback, private, link-local, CGNAT, reserved and multicast", () => {
    for (const ip of [
      "127.0.0.1",
      "10.1.2.3",
      "172.16.0.1",
      "172.31.255.255",
      "192.168.1.1",
      "169.254.169.254",
      "100.64.0.1",
      "0.0.0.0",
      "224.0.0.1",
      "255.255.255.255",
      "::1",
      "::",
      "fc00::1",
      "fd12:3456::1",
      "fe80::1",
      "ff02::1",
      "::ffff:127.0.0.1",
      "::ffff:169.254.169.254",
      "64:ff9b::a9fe:a9fe",
      "2002:c0a8:0101::1",
      "192.88.99.1",
      // Outside global unicast 2000::/3: IPv4-translated loopback and metadata,
      // IPv4-compatible, site-local, discard.
      "::ffff:0:7f00:1",
      "::ffff:0:a9fe:a9fe",
      "::8.8.8.8",
      "fec0::1",
      "100::1",
      // Inside 2000::/3 but embedding another address or reserved.
      "2002:0808:0808::1",
      "2001::1",
      "2001:10::1",
      "2001:20::1",
      "2001:db8::1",
      "3fff::1",
    ]) {
      expect({ ip, public: isPublicAddress(ip) }).toEqual({ ip, public: false });
    }
  });

  test("accepts public addresses", () => {
    for (const ip of ["93.184.216.34", "172.32.0.1", "8.8.8.8", "2606:4700::6810:84e5", "::ffff:8.8.8.8", "2001:4860::8888", "3fff:1000::1"]) {
      expect({ ip, public: isPublicAddress(ip) }).toEqual({ ip, public: true });
    }
  });

  test("isLoopbackAddress", () => {
    expect(isLoopbackAddress("127.0.0.1")).toBe(true);
    expect(isLoopbackAddress("::1")).toBe(true);
    expect(isLoopbackAddress("::ffff:127.0.0.2")).toBe(true);
    expect(isLoopbackAddress("10.0.0.1")).toBe(false);
  });
});

describe("assertFetchableUrl", () => {
  test("accepts https on a public host", async () => {
    const url = await assertFetchableUrl("https://feed.example/events.json", { resolve: publicDns });
    expect(url.hostname).toBe("feed.example");
  });

  test("refuses http, credentials and other schemes", async () => {
    await expect(assertFetchableUrl("http://feed.example/x", { resolve: publicDns })).rejects.toThrow(/not https/);
    await expect(assertFetchableUrl("https://u:p@feed.example/x", { resolve: publicDns })).rejects.toThrow(/credentials/);
    await expect(assertFetchableUrl("file:///etc/passwd", { resolve: publicDns })).rejects.toThrow(/not https/);
    await expect(assertFetchableUrl("not a url")).rejects.toThrow(FeedError);
  });

  test("refuses a host that is, or resolves to, a non-public address", async () => {
    await expect(assertFetchableUrl("https://169.254.169.254/latest")).rejects.toThrow(/not a public address/);
    await expect(assertFetchableUrl("https://[::1]/x")).rejects.toThrow(/not a public address/);
    await expect(assertFetchableUrl("https://localhost/x")).rejects.toThrow(/not a public address/);
    await expect(
      assertFetchableUrl("https://rebind.example/x", { resolve: async () => ["93.184.216.34", "10.0.0.5"] }),
    ).rejects.toThrow(/not a public address/);
    await expect(
      assertFetchableUrl("https://gone.example/x", {
        resolve: async () => {
          throw new Error("ENOTFOUND");
        },
      }),
    ).rejects.toThrow(/does not resolve/);
  });

  test("the operator's loopback allowance admits loopback only", async () => {
    await expect(assertFetchableUrl("http://127.0.0.1:9/x", { allowLoopback: true })).resolves.toBeInstanceOf(URL);
    await expect(assertFetchableUrl("http://localhost:9/x", { allowLoopback: true })).resolves.toBeInstanceOf(URL);
    await expect(assertFetchableUrl("http://10.0.0.1/x", { allowLoopback: true })).rejects.toThrow(/not https/);
    await expect(assertFetchableUrl("https://10.0.0.1/x", { allowLoopback: true })).rejects.toThrow(/not a public/);
  });
});

describe("createFeedFetcher", () => {
  // No socket is opened: the HTTP client is a fake answering by path, and the
  // loopback allowance lets the 127.0.0.1 URLs pass the address check without
  // a DNS lookup.
  const base = "http://127.0.0.1:9";
  const requested: string[] = [];
  const fakeFetch = async (url: URL): Promise<Response> => {
    requested.push(url.pathname);
    switch (url.pathname) {
      case "/ok":
        return new Response('{"events":[]}', { headers: { "content-type": "application/json" } });
      case "/broken":
        return new Response("oops", { status: 500 });
      case "/hop":
        return new Response(null, { status: 302, headers: { location: "/ok" } });
      case "/escape":
        return new Response(null, { status: 302, headers: { location: "http://10.0.0.1/x" } });
      case "/slow-body":
        return new Response(
          new ReadableStream({
            start(controller) {
              controller.enqueue(new TextEncoder().encode('{"events":'));
              // Never closes: the deadline must end the read.
            },
          }),
        );
      case "/loop":
        return new Response(null, { status: 302, headers: { location: "/loop" } });
      case "/declared-huge":
        return new Response("{}", { headers: { "content-length": String(MAX_FEED_BYTES + 1) } });
      case "/huge":
        return new Response("x".repeat(MAX_FEED_BYTES + 1));
      case "/unreachable":
        throw new TypeError("connection refused");
      default:
        return new Response("no", { status: 404 });
    }
  };
  const fetchText = createFeedFetcher({ allowLoopback: true, sameHostGapMs: 0, fetchImpl: fakeFetch });

  test("returns the body of a 2xx and the URL that answered", async () => {
    expect(await fetchText(`${base}/ok`)).toEqual({ body: '{"events":[]}', url: `${base}/ok` });
  });

  test("sends FEED_USER_AGENT on the first request and on every redirect hop", async () => {
    const agents: (string | null)[] = [];
    const recordingFetch = async (url: URL, init: RequestInit): Promise<Response> => {
      agents.push(new Headers(init.headers).get("user-agent"));
      return fakeFetch(url);
    };
    const fetchRecorded = createFeedFetcher({ allowLoopback: true, sameHostGapMs: 0, fetchImpl: recordingFetch });
    await fetchRecorded(`${base}/hop`);
    // Pinned as a literal on purpose: read FEED_USER_AGENT's doc before changing it.
    expect(agents).toEqual(["calendar-check/1.0", "calendar-check/1.0"]);
  });

  test("a non-2xx status or an unreachable host is the feed's failure", async () => {
    await expect(fetchText(`${base}/broken`)).rejects.toThrow(/answered HTTP 500/);
    await expect(fetchText(`${base}/unreachable`)).rejects.toThrow(/could not be reached/);
  });

  test("follows a redirect, checking the hop, and stops a loop", async () => {
    expect(await fetchText(`${base}/hop`)).toEqual({ body: '{"events":[]}', url: `${base}/ok` });
    requested.length = 0;
    await expect(fetchText(`${base}/escape`)).rejects.toThrow(/redirected from this machine to 10\.0\.0\.1/);
    // The refused hop is never requested.
    expect(requested).toEqual(["/escape"]);
    await expect(fetchText(`${base}/loop`)).rejects.toThrow(/redirected more than/);
  });

  test("refuses a body over the cap, declared or streamed", async () => {
    await expect(fetchText(`${base}/declared-huge`)).rejects.toThrow(/larger than/);
    await expect(fetchText(`${base}/huge`)).rejects.toThrow(/larger than/);
  });

  test("a body that stalls past the deadline is refused, not returned cut short", async () => {
    const quick = createFeedFetcher({ allowLoopback: true, sameHostGapMs: 0, fetchImpl: fakeFetch, timeoutMs: 50 });
    await expect(quick(`${base}/slow-body`)).rejects.toThrow(/did not answer within/);
  });

  test("keeps the gap between requests to one host", async () => {
    const paced = createFeedFetcher({ allowLoopback: true, sameHostGapMs: 200, fetchImpl: fakeFetch });
    const started = Date.now();
    await paced(`${base}/ok`);
    await paced(`${base}/ok`);
    expect(Date.now() - started).toBeGreaterThanOrEqual(190);
  });

  test("without the allowance, a loopback feed is refused before any request", async () => {
    requested.length = 0;
    await expect(createFeedFetcher({ fetchImpl: fakeFetch })(`${base}/ok`)).rejects.toThrow(/not https/);
    expect(requested).toEqual([]);
  });
});

describe("createFeedFetcher: the loopback allowance stays with where the fetch started", () => {
  // A public feed that redirects into this machine, and a loopback feed that
  // redirects out to a public host. Neither request opens a socket.
  const hops = async (url: URL): Promise<Response> => {
    if (url.hostname === "feed.example") {
      return new Response(null, { status: 302, headers: { location: "http://127.0.0.1:8080/admin/secret" } });
    }
    if (url.pathname === "/out") return new Response(null, { status: 302, headers: { location: "https://feed.example/x" } });
    return new Response("{}");
  };

  test("a public feed cannot redirect to loopback, even with the allowance", async () => {
    const fetchText = createFeedFetcher({ allowLoopback: true, sameHostGapMs: 0, fetchImpl: hops, resolve: publicDns });
    await expect(fetchText("https://feed.example/events.json")).rejects.toThrow(/not https/);
  });

  test("a loopback feed cannot redirect to a public host", async () => {
    const fetchText = createFeedFetcher({ allowLoopback: true, sameHostGapMs: 0, fetchImpl: hops, resolve: publicDns });
    await expect(fetchText("http://127.0.0.1:9/out")).rejects.toThrow(/redirected from this machine to feed\.example/);
  });
});

describe("shareFeedFetches", () => {
  test("sends each URL once and gives every caller the same answer, a failure included", async () => {
    const sent: string[] = [];
    const counted = async (url: URL): Promise<Response> => {
      sent.push(url.pathname);
      return url.pathname === "/down" ? new Response("no", { status: 503 }) : new Response(`{"page":"${url.pathname}"}`);
    };
    const fetchText = shareFeedFetches(createFeedFetcher({ sameHostGapMs: 0, fetchImpl: counted, resolve: publicDns }));

    const [a, b] = await Promise.all([fetchText("https://feed.example/a"), fetchText("https://feed.example/a")]);
    expect(b).toEqual(a);
    expect(await fetchText("https://feed.example/a")).toEqual(a);
    expect(await fetchText("https://feed.example/b")).toEqual({ body: '{"page":"/b"}', url: "https://feed.example/b" });
    expect(sent).toEqual(["/a", "/b"]);

    const first = await fetchText("https://feed.example/down").catch((e: unknown) => e);
    const second = await fetchText("https://feed.example/down").catch((e: unknown) => e);
    expect(first).toBeInstanceOf(FeedError);
    expect(second).toBe(first);
    expect((first as FeedError).message).toBe("the feed at feed.example answered HTTP 503");
    expect(sent).toEqual(["/a", "/b", "/down"]);
  });

  test("a fetcher's synchronous throw is shared like any other failure", async () => {
    let calls = 0;
    const throwsAtOnce = ((url: string) => {
      calls++;
      throw new FeedError(`refused ${url}`);
    }) as unknown as FeedFetcher;
    const fetchText = shareFeedFetches(throwsAtOnce);
    await expect(fetchText("https://feed.example/a")).rejects.toThrow("refused https://feed.example/a");
    await expect(fetchText("https://feed.example/a")).rejects.toThrow("refused https://feed.example/a");
    expect(calls).toBe(1);
  });
});
