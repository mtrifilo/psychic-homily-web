/**
 * The one network path for recipe feeds.
 *
 * A recipe URL is written by an admin but is still input this CLI did not
 * choose, and the CLI runs with the operator's network position and an admin
 * token. So a feed URL must be https on a public host: no IP literal or
 * hostname that resolves into loopback, private, link-local, CGNAT, multicast
 * or reserved space. Every redirect hop is checked the same way. The response
 * is capped in size, and the request and its body share one deadline.
 *
 * Residual risk, accepted for a CLI: the address check resolves the name, and
 * fetch() resolves it again, so a DNS answer that changes between the two
 * (rebinding) is not caught.
 */
import { lookup } from "node:dns/promises";
import { isIP } from "node:net";
import { FeedError, type FeedFetcher, type FeedResponse } from "./types";

export const FEED_TIMEOUT_MS = 30_000;
export const MAX_FEED_BYTES = 5 * 1024 * 1024;
export const MAX_FEED_REDIRECTS = 3;
/**
 * Sent on every feed request. It names no person and no site. TicketWeb list
 * pages (ticketweb-list) behind Cloudflare answered HTTP 403 to a bare
 * "Mozilla/5.0" (13 of 15 venues in Dec 2026) and 200 to this value. Before
 * changing it, fetch those venues' pages with the new value, not only the
 * sources already scripted: their recipes are re-kinded only once it works.
 */
export const FEED_USER_AGENT = "calendar-check/1.0";
/** Recorded recipes ask for at least this gap between requests to one host. */
export const SAME_HOST_GAP_MS = 1_000;

export interface FeedFetchOptions {
  /**
   * Permit http and loopback hosts (localhost, 127.0.0.0/8, ::1), for a run
   * against a feed served on this machine. Set by the operator, never by a
   * recipe. Private and link-local space stays refused. A fetch that starts on
   * a public host stays public through its redirects, and one that starts on
   * loopback stays on loopback, so a public feed cannot redirect into this
   * machine.
   */
  allowLoopback?: boolean;
  /** Name resolution, injectable for tests. Returns every address. */
  resolve?: (hostname: string) => Promise<string[]>;
  /** The gap between requests to one host; SAME_HOST_GAP_MS unless a test sets it. */
  sameHostGapMs?: number;
  /** The HTTP client, injectable so tests never open a socket. */
  fetchImpl?: (url: URL, init: RequestInit) => Promise<Response>;
  /** The deadline for one request and its body; FEED_TIMEOUT_MS unless a test sets it. */
  timeoutMs?: number;
}

async function resolveAll(hostname: string): Promise<string[]> {
  const answers = await lookup(hostname, { all: true, verbatim: true });
  return answers.map((a) => a.address);
}

function ipv4Octets(address: string): number[] | null {
  if (isIP(address) !== 4) return null;
  return address.split(".").map(Number);
}

/** Whether an IPv4 address is in loopback space (127.0.0.0/8). */
function isLoopbackV4(o: number[]): boolean {
  return o[0] === 127;
}

/** Whether an IPv4 address may be fetched: not loopback, private or reserved. */
function isPublicV4(o: number[]): boolean {
  const [a, b, c] = o;
  if (a === 0 || a === 10 || a === 127) return false;
  if (a === 100 && b >= 64 && b <= 127) return false; // CGNAT
  if (a === 169 && b === 254) return false; // link-local, cloud metadata
  if (a === 172 && b >= 16 && b <= 31) return false;
  if (a === 192 && b === 168) return false;
  if (a === 192 && b === 0 && (c === 0 || c === 2)) return false;
  if (a === 198 && (b === 18 || b === 19)) return false; // benchmarking
  if (a === 198 && b === 51 && c === 100) return false;
  if (a === 203 && b === 0 && c === 113) return false;
  if (a === 192 && b === 88 && c === 99) return false; // 6to4 relay anycast
  if (a >= 224) return false; // multicast and reserved
  return true;
}

/** The 8 hextets of an IPv6 address, or null. Handles "::" and an IPv4 tail. */
function ipv6Hextets(address: string): number[] | null {
  if (isIP(address) !== 6) return null;
  let text = address.toLowerCase().split("%")[0];
  const v4Tail = /(\d+\.\d+\.\d+\.\d+)$/.exec(text);
  if (v4Tail) {
    const o = v4Tail[1].split(".").map(Number);
    text = `${text.slice(0, v4Tail.index)}${((o[0] << 8) | o[1]).toString(16)}:${((o[2] << 8) | o[3]).toString(16)}`;
  }
  const [head, tail] = text.includes("::") ? text.split("::") : [text, undefined];
  const headParts = head ? head.split(":") : [];
  const tailParts = tail ? tail.split(":") : [];
  const fill = tail === undefined ? [] : new Array(8 - headParts.length - tailParts.length).fill("0");
  const parts = [...headParts, ...fill, ...tailParts];
  if (parts.length !== 8) return null;
  return parts.map((p) => parseInt(p, 16));
}

function embeddedV4(h: number[]): number[] {
  return [h[6] >> 8, h[6] & 0xff, h[7] >> 8, h[7] & 0xff];
}

/** Whether an address (either family) is loopback. */
export function isLoopbackAddress(address: string): boolean {
  const v4 = ipv4Octets(address);
  if (v4) return isLoopbackV4(v4);
  const h = ipv6Hextets(address);
  if (!h) return false;
  if (h.slice(0, 7).every((x) => x === 0) && h[7] === 1) return true;
  if (h.slice(0, 5).every((x) => x === 0) && h[5] === 0xffff) return isLoopbackV4(embeddedV4(h));
  return false;
}

/**
 * Whether an address (either family) may be fetched. IPv6 is held to a
 * positive rule, the one backend/internal/utils/urlguard uses: public only
 * inside global unicast 2000::/3, minus the prefixes in it that embed another
 * address or are reserved. Listing the bad IPv6 ranges instead misses some
 * (IPv4-translated, site-local, discard) and every future reservation.
 */
export function isPublicAddress(address: string): boolean {
  const v4 = ipv4Octets(address);
  if (v4) return isPublicV4(v4);
  const h = ipv6Hextets(address);
  if (!h) return false;
  if (h.slice(0, 5).every((x) => x === 0) && h[5] === 0xffff) return isPublicV4(embeddedV4(h)); // IPv4-mapped
  if ((h[0] & 0xe000) !== 0x2000) return false;
  if (h[0] === 0x2002) return false; // 6to4: embeds an IPv4 host
  if (h[0] === 0x2001 && h[1] === 0) return false; // Teredo: relays to IPv4
  if (h[0] === 0x2001 && h[1] === 0x0db8) return false; // documentation
  if (h[0] === 0x2001 && ((h[1] & 0xfff0) === 0x0010 || (h[1] & 0xfff0) === 0x0020)) return false; // ORCHID
  if (h[0] === 0x3fff && (h[1] & 0xf000) === 0) return false; // documentation (3fff::/20)
  return true;
}

const LOOPBACK_NAMES = /^(?:localhost|.+\.localhost)$/i;

/** Which hosts one hop may reach: public only, loopback only, or either (the first hop under allowLoopback). */
type HostClass = "public" | "loopback" | "either";

/**
 * Throw FeedError unless the URL may be fetched. Errors name the host only:
 * a recipe URL may carry a public key the reason should not repeat.
 */
export async function assertFetchableUrl(raw: string, options: FeedFetchOptions = {}): Promise<URL> {
  return (await checkHop(raw, options.allowLoopback ? "either" : "public", options)).url;
}

async function checkHop(
  raw: string,
  allowed: HostClass,
  options: FeedFetchOptions,
): Promise<{ url: URL; loopback: boolean }> {
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    throw new FeedError("the feed URL is not a valid URL");
  }
  if (url.username || url.password) throw new FeedError("the feed URL carries credentials");
  const host = url.hostname.replace(/^\[|\]$/g, "");
  if (url.protocol !== "https:" && url.protocol !== "http:") {
    throw new FeedError(`the feed URL for ${host} is not https`);
  }

  let addresses: string[];
  if (isIP(host)) {
    addresses = [host];
  } else if (LOOPBACK_NAMES.test(host)) {
    addresses = ["127.0.0.1"];
  } else {
    try {
      addresses = await (options.resolve ?? resolveAll)(host);
    } catch {
      throw new FeedError(`the feed host ${host} does not resolve`);
    }
    if (addresses.length === 0) throw new FeedError(`the feed host ${host} does not resolve`);
  }

  const loopback = addresses.every(isLoopbackAddress);
  if (loopback && allowed !== "public") return { url, loopback: true };
  if (allowed === "loopback") throw new FeedError(`the feed redirected from this machine to ${host}`);
  if (url.protocol !== "https:") throw new FeedError(`the feed URL for ${host} is not https`);
  if (!addresses.every(isPublicAddress)) {
    throw new FeedError(`the feed host ${host} is not a public address`);
  }
  return { url, loopback: false };
}

/**
 * A FeedFetcher over the network: checks every hop, follows at most
 * MAX_FEED_REDIRECTS redirects, keeps SAME_HOST_GAP_MS between requests to one
 * host, and refuses a non-2xx status, a body over MAX_FEED_BYTES and a
 * request whose answer, body included, takes longer than FEED_TIMEOUT_MS.
 */
export function createFeedFetcher(options: FeedFetchOptions = {}): FeedFetcher {
  const lastRequestAt = new Map<string, number>();
  const gap = options.sameHostGapMs ?? SAME_HOST_GAP_MS;
  const timeoutMs = options.timeoutMs ?? FEED_TIMEOUT_MS;
  const send = options.fetchImpl ?? ((url: URL, init: RequestInit) => fetch(url, init));

  async function paced(host: string): Promise<void> {
    const last = lastRequestAt.get(host);
    const wait = last === undefined ? 0 : last + gap - Date.now();
    if (wait > 0) await Bun.sleep(wait);
    lastRequestAt.set(host, Date.now());
  }

  return async function fetchText(raw: string): Promise<FeedResponse> {
    let target = raw;
    let allowed: HostClass = options.allowLoopback ? "either" : "public";
    for (let hop = 0; hop <= MAX_FEED_REDIRECTS; hop++) {
      const checked = await checkHop(target, allowed, options);
      const url = checked.url;
      allowed = checked.loopback ? "loopback" : "public";
      await paced(url.host);
      const signal = AbortSignal.timeout(timeoutMs);
      const tooSlow = new FeedError(`the feed at ${url.hostname} did not answer within ${timeoutMs / 1000} s`);
      let response: Response;
      try {
        response = await send(url, {
          method: "GET",
          redirect: "manual",
          headers: { "User-Agent": FEED_USER_AGENT, Accept: "application/json, */*;q=0.5" },
          signal,
        });
      } catch (err) {
        const timedOut = err instanceof Error && (err.name === "TimeoutError" || err.name === "AbortError");
        throw timedOut ? tooSlow : new FeedError(`the feed at ${url.hostname} could not be reached`);
      }
      if (response.status >= 300 && response.status < 400) {
        const location = response.headers.get("location");
        await response.body?.cancel();
        if (!location) throw new FeedError(`the feed at ${url.hostname} redirected with no location`);
        try {
          target = new URL(location, url).toString();
        } catch {
          throw new FeedError(`the feed at ${url.hostname} redirected to an invalid URL`);
        }
        continue;
      }
      if (!response.ok) {
        await response.body?.cancel();
        throw new FeedError(`the feed at ${url.hostname} answered HTTP ${response.status}`);
      }
      return { body: await readCapped(response, url.hostname, signal, tooSlow), url: url.toString() };
    }
    throw new FeedError(`the feed redirected more than ${MAX_FEED_REDIRECTS} times`);
  };
}

/**
 * A FeedFetcher that sends each URL at most once and gives every later caller
 * the first call's answer, a failure included. The exact URL names the
 * request (see FeedFetcher). Answers are held for the fetcher's lifetime, so
 * drop it once its last caller is done.
 */
export function shareFeedFetches(fetchText: FeedFetcher): FeedFetcher {
  const answers = new Map<string, Promise<FeedResponse>>();
  return (url) => {
    let answer = answers.get(url);
    if (answer === undefined) {
      // The async wrapper turns a fetcher's synchronous throw into a stored
      // rejection, so that failure is shared too instead of re-sent.
      answer = (async () => fetchText(url))();
      answers.set(url, answer);
    }
    return answer;
  };
}

/**
 * Read the body under the size cap and the request's deadline. The deadline
 * cancels the reader itself, so a server that sends headers and then trickles
 * the body cannot hold the run, and a body cut off by the deadline is never
 * returned as if complete.
 */
async function readCapped(response: Response, hostname: string, signal: AbortSignal, tooSlow: FeedError): Promise<string> {
  const declared = Number(response.headers.get("content-length"));
  if (Number.isFinite(declared) && declared > MAX_FEED_BYTES) {
    await response.body?.cancel();
    throw new FeedError(`the feed at ${hostname} is larger than ${MAX_FEED_BYTES / (1024 * 1024)} MiB`);
  }
  if (!response.body) return "";
  const reader = response.body.getReader();
  const onAbort = () => void reader.cancel().catch(() => {});
  if (signal.aborted) onAbort();
  signal.addEventListener("abort", onAbort, { once: true });
  const chunks: Uint8Array[] = [];
  let size = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (signal.aborted) throw tooSlow;
      if (done) break;
      size += value.byteLength;
      if (size > MAX_FEED_BYTES) {
        await reader.cancel();
        throw new FeedError(`the feed at ${hostname} is larger than ${MAX_FEED_BYTES / (1024 * 1024)} MiB`);
      }
      chunks.push(value);
    }
  } catch (err) {
    if (err instanceof FeedError) throw err;
    if (signal.aborted) throw tooSlow;
    throw new FeedError(`the feed at ${hostname} stopped mid-response`);
  } finally {
    signal.removeEventListener("abort", onAbort);
  }
  return new TextDecoder().decode(Buffer.concat(chunks));
}
