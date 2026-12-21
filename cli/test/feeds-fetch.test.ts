import { describe, test, expect, afterAll } from "bun:test";
import {
  assertFetchableUrl,
  createFeedFetcher,
  isLoopbackAddress,
  isPublicAddress,
  MAX_FEED_BYTES,
} from "../src/lib/feeds/fetchFeed";
import { FeedError } from "../src/lib/feeds/types";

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
    ]) {
      expect(isPublicAddress(ip)).toBe(false);
    }
  });

  test("accepts public addresses", () => {
    for (const ip of ["93.184.216.34", "172.32.0.1", "8.8.8.8", "2606:4700::6810:84e5", "::ffff:8.8.8.8"]) {
      expect(isPublicAddress(ip)).toBe(true);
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
  // A loopback server standing in for a feed host; it serves recorded shapes,
  // never reaches the internet, and binds an OS-chosen port.
  const server = Bun.serve({
    port: 0,
    hostname: "127.0.0.1",
    fetch(req) {
      const path = new URL(req.url).pathname;
      if (path === "/ok") return new Response('{"events":[]}', { headers: { "content-type": "application/json" } });
      if (path === "/broken") return new Response("oops", { status: 500 });
      if (path === "/hop") return new Response(null, { status: 302, headers: { location: "/ok" } });
      if (path === "/escape") return new Response(null, { status: 302, headers: { location: "http://10.0.0.1/x" } });
      if (path === "/loop") return new Response(null, { status: 302, headers: { location: "/loop" } });
      if (path === "/huge") return new Response("x".repeat(MAX_FEED_BYTES + 1));
      return new Response("no", { status: 404 });
    },
  });
  afterAll(() => server.stop(true));
  const base = `http://127.0.0.1:${server.port}`;
  const fetchText = createFeedFetcher({ allowLoopback: true, sameHostGapMs: 0 });

  test("returns the body of a 2xx", async () => {
    expect(await fetchText(`${base}/ok`)).toBe('{"events":[]}');
  });

  test("a non-2xx status is the feed's failure", async () => {
    await expect(fetchText(`${base}/broken`)).rejects.toThrow(/answered HTTP 500/);
  });

  test("follows a redirect, checking the hop, and stops a loop", async () => {
    expect(await fetchText(`${base}/hop`)).toBe('{"events":[]}');
    await expect(fetchText(`${base}/escape`)).rejects.toThrow(/not https/);
    await expect(fetchText(`${base}/loop`)).rejects.toThrow(/redirected more than/);
  });

  test("refuses a body over the cap", async () => {
    await expect(fetchText(`${base}/huge`)).rejects.toThrow(/larger than/);
  });

  test("keeps the gap between requests to one host", async () => {
    const paced = createFeedFetcher({ allowLoopback: true, sameHostGapMs: 200 });
    const started = Date.now();
    await paced(`${base}/ok`);
    await paced(`${base}/ok`);
    expect(Date.now() - started).toBeGreaterThanOrEqual(190);
  });

  test("without the allowance, a loopback feed is refused before any request", async () => {
    await expect(createFeedFetcher()(`${base}/ok`)).rejects.toThrow(/not https/);
  });
});
