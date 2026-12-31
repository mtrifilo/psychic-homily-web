import { printable } from "./radio";

/** The most characters the API takes for a source URL. */
const SOURCE_MAX_LENGTH = 2048;

/**
 * What keeps `value` from being the address of a source page, or null. `what`
 * names it in the message. Refuses at least what the API's ValidateHTTPURL
 * (backend/internal/utils/url.go) does, which reads URLs more strictly than
 * `URL`. The page is not requested.
 */
export function sourceUrlProblem(value: string, what: string): string | null {
  const source = value.trim();
  if (source.length > SOURCE_MAX_LENGTH) {
    return `${what} can have ${SOURCE_MAX_LENGTH} characters at most`;
  }
  const beforeFragment = source.split("#", 1)[0];
  const path = beforeFragment.split("?", 1)[0];
  const fragment = source.slice(beforeFragment.length);
  if (
    // As written, because URL would also read "https:example.com". A name and a
    // port at most: no user or password, which can dress up another site. Dots
    // alone ("https://...") are a placeholder.
    !/^https?:\/\/(?=[^/?#:]*[\p{L}\p{N}])[\p{L}\p{M}\p{N}._-]+(:\d+)?([/?#]|$)/iu.test(source) ||
    // Joiners are letters' parts in some scripts. No other invisible character may hide in an address.
    /(?![\u200c\u200d])[\s\\\p{Cc}\p{Cf}]/u.test(source) ||
    /%(?![0-9a-f]{2})/i.test(path + fragment) ||
    !URL.canParse(source)
  ) {
    return `${what} must be a full http or https URL, got ${printable(JSON.stringify(source))}`;
  }
  return null;
}
