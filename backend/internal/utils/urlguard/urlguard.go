// Package urlguard decides whether a user-supplied URL may be STORED, by
// classifying where its host actually points.
//
// The value it protects is show/entity image_url: writable by any
// email-verified user, and later fetched server-side by the share-card renderer
// (frontend/lib/og/remoteImage.ts). That renderer runs on the edge, which
// exposes no resolver, so it can only classify hosts that are already IP
// literals. A hostname that RESOLVES to 169.254.169.254 is invisible to it.
// Resolution happens here, at the write boundary, which is the only layer that
// has a resolver — so this is the layer that can close that gap.
//
// The two layers are complementary, not redundant:
//
//	write time (here)  — resolve the host, refuse a name that points inward.
//	fetch time (edge)  — re-check the IP LITERAL on every hop of every fetch,
//	                     which is what covers rows written before this guard
//	                     existed, and what covers a redirect chain this layer
//	                     never sees.
//
// What NEITHER of those two image_url layers covers, stated plainly so nobody
// has to rediscover it: DNS rebinding. An attacker who controls a zone can answer with a public
// address while this guard resolves, then flip to 169.254.169.254 before the
// card renders. The edge cannot catch it either — for a hostname it checks the
// NAME, not the address it will connect to, because it has no resolver. What
// bounds the damage is the far end of the pipe: only a parseable PNG, JPEG or
// GIF is ever drawn, so nothing read from an internal service comes back out
// on the card. What remains is blind request forgery. Closing it needs
// resolve-then-PIN (hand the fetcher the vetted IP, not the name), which is a
// change to the fetch layer, not to this one.
//
// Nothing here fetches. It parses, classifies, and resolves. For server-side
// fetchers it also provides DialControl, a net.Dialer hook that applies the
// same classification to the address each connection actually dials, which is
// what holds against rebinding on those fetch paths.
package urlguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/idna"
)

// Resolver is the DNS surface the guard needs. *net.Resolver satisfies it; a
// map-backed stub (MapResolver) satisfies it in tests, which must not depend on
// the machine's DNS.
type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// resolveTimeout bounds the lookup a write path waits on. A write blocked on a
// hostile nameserver is a worse outcome than a rejected flyer, and 2s is the
// same budget the edge renderer gives the whole fetch.
const resolveTimeout = 2 * time.Second

// Guard classifies URLs against a resolver.
type Guard struct {
	resolver Resolver
	timeout  time.Duration
}

// New returns a Guard using r, or the process resolver when r is nil.
func New(r Resolver) *Guard {
	if r == nil {
		r = net.DefaultResolver
	}
	return &Guard{resolver: r, timeout: resolveTimeout}
}

// Default is the guard the API write paths use. Tests replace its resolver via
// UseResolver rather than constructing their own, because the validators in
// internal/api/handlers/shared reach it as package state. Because it IS package
// state, a test that swaps it must not call t.Parallel.
var Default = New(nil)

// UseResolver swaps g's resolver and returns a func restoring the previous one,
// so a test reads `defer urlguard.Default.UseResolver(stub)()`.
func (g *Guard) UseResolver(r Resolver) (restore func()) {
	previous := g.resolver
	if r == nil {
		r = net.DefaultResolver
	}
	g.resolver = r
	return func() { g.resolver = previous }
}

// blockedHostNames and blockedHostSuffixes refuse names that denote "this
// machine" or a private namespace WITHOUT waiting on a resolver. Resolution
// below would catch localhost anyway; these are kept because they are free, and
// because they still hold when a split-horizon resolver answers with a public
// address for a name that is internal by construction.
//
// The set matches the edge guard's (frontend/lib/og/remoteImage.ts) so the two
// layers agree on what a "name that is internal on its face" is. The tests of
// both hold their lists to testdata/host_spellings.json.
var blockedHostNames = map[string]bool{
	"localhost":                true,
	"metadata.google.internal": true,
}

var blockedHostSuffixes = []string{".localhost", ".local", ".internal"}

// Validate reports why rawURL must not be stored in fieldName, or nil when the
// URL points somewhere public. Empty input passes so callers keep their
// "clear the field with an empty string" semantics.
//
// It fails CLOSED on anything it can inspect and does not like: an unparseable
// URL, a non-http scheme, a missing host, a host that IS a non-public address,
// a name that is internal on its face, a name that resolves to a non-public
// address. Rejecting an unparseable URL also covers the divergence Go's
// stricter parser creates: a host spelling Go refuses but the WHATWG parser at
// the edge would accept never reaches the column.
//
// It deliberately does NOT reject a name that fails to RESOLVE. That looks like
// a hole and is not worth what closing it costs:
//
//   - It closes nothing. The attack it appears to stop is an attacker whose
//     nameserver answers our resolver differently from the fetcher's. Such an
//     attacker does not need it — plain DNS rebinding (answer public now, flip
//     to 169.254.169.254 before the card renders) reaches the same place, is
//     strictly easier, and no write-time check can see it.
//   - It breaks ordinary editing, certainly and repeatedly. A flyer host that
//     later expires would otherwise make the whole show uneditable: the edit
//     form re-sends the stored image_url with every submit, so a dead flyer
//     host would 422 a title fix. A resolver blip would do the same to every
//     show that has a flyer.
//
// So an unresolvable host is treated as what it is — a URL that will render no
// image — and is left to the fetch layer.
//
// fieldName is the user-facing label interpolated into the message. The message
// names the HOST, never the addresses it resolved to: a submitter needs to know
// which host was refused, and echoing internal addresses back would hand over
// exactly the information an SSRF probe is looking for.
func (g *Guard) Validate(ctx context.Context, rawURL, fieldName string) error {
	host, err := CheckLiteralHost(rawURL, fieldName)
	if err != nil {
		return err
	}
	if host == "" {
		// Empty value, or a literal that already cleared the address check.
		return nil
	}
	return g.hostResolvesPublic(ctx, fieldName, host)
}

// CheckLiteralHost applies every classification that needs no resolver: parse,
// scheme, reading the host as the URL parser reads it (readHost), IP-literal
// address check, and the internal-name list. It returns the normalized host
// still awaiting DNS, or "" when there is nothing left to resolve (an empty
// value, or a public IP literal, which is already the address anything will
// connect to).
//
// It is separate from Validate so a caller that cannot afford a lookup per
// value — the discovery importer takes up to 100 events per request — can still
// refuse the literal forms, which are the ones an attacker actually writes.
func CheckLiteralHost(rawURL, fieldName string) (host string, err error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", nil
	}
	u, parseErr := url.Parse(trimmed)
	if parseErr != nil {
		return "", fmt.Errorf("%s must be a valid URL", fieldName)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%s must use http or https scheme", fieldName)
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("%s must include a host", fieldName)
	}

	host, ip, err := readHost(trimmed, u)
	if err != nil {
		return "", fmt.Errorf("%s host %q is not a valid hostname", fieldName, u.Hostname())
	}
	if ip != nil {
		if !IsPublicIP(ip) {
			return "", blockedHostError(fieldName, host)
		}
		// A public literal needs no resolution.
		return "", nil
	}
	if isBlockedHostName(host) {
		return "", blockedHostError(fieldName, host)
	}
	return host, nil
}

// errNotAHost is readHost's answer for a host it does not accept: one the URL
// parser refuses, or one of the stricter cases readHost lists.
var errNotAHost = errors.New("not a host")

// readHost reads the host of rawURL, which url.Parse turned into u, as the
// WHATWG URL parser reads it, because that is the parser the share-card
// renderer and every browser use. The answer is an address (ip set), a name (ip
// nil, host in its ASCII form without the root dot), or errNotAHost.
//
// The parser's order is part of the contract: fold the whole host first, then
// split it on dots, then decide between address and name. Folding changes
// letters, digits and full stops alike, so nothing may be trimmed or
// classified before it.
//
// It is stricter than the parser on ASCII percent-encoding (refused by
// url.Parse), on code points and hyphen positions idna.Lookup does not allow,
// and on empty labels, which name nothing in DNS. It is looser only on some
// malformed Punycode and right-to-left labels: it returns a name for them where
// the parser refuses the URL.
func readHost(rawURL string, u *url.URL) (host string, ip net.IP, err error) {
	// u.Host has to be the whole host as written. url.Parse's own check of that
	// depends on the Go release.
	if written, err := url.PathUnescape(writtenHost(rawURL)); err != nil || written != u.Host {
		return "", nil, errNotAHost
	}

	host = u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		// Brackets hold an IPv6 address without a zone, and nothing else.
		ip = ParseHostIP(host)
		if ip == nil || !strings.Contains(host, ":") {
			return "", nil, errNotAHost
		}
		return host, ip, nil
	}

	// Lowercasing first applies case mappings newer than idna's Unicode tables
	// (U+1E9E to U+00DF) and replaces invalid UTF-8, which idna then refuses.
	// strings.ToLower maps rune to rune, so the one letter whose lowercase is two
	// runes is mapped by hand.
	host = strings.ToLower(strings.ReplaceAll(host, "\u0130", "i\u0307"))
	host, err = idna.Lookup.ToASCII(host)
	if err != nil {
		return "", nil, errNotAHost
	}
	host = strings.TrimSuffix(host, ".")
	labels := strings.Split(host, ".")
	if slices.Contains(labels, "") {
		return "", nil, errNotAHost
	}
	if ip = ParseHostIP(host); ip != nil {
		return host, ip, nil
	}
	// A numeric last label makes the whole host an IPv4 address or nothing.
	if isNumericLabel(labels[len(labels)-1]) {
		return "", nil, errNotAHost
	}
	return host, nil, nil
}

// writtenHost returns the host and port of an absolute URL as they are written:
// after the scheme and any userinfo, up to the path, query or fragment.
func writtenHost(rawURL string) string {
	_, rest, _ := strings.Cut(rawURL, "://")
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		rest = rest[:end]
	}
	return rest[strings.LastIndexByte(rest, '@')+1:]
}

// hostResolvesPublic rejects a name when ANY address it resolves to is
// non-public. Any, not all: a name answering with one public and one loopback
// address hands the fetcher a choice we do not control.
//
// A lookup that fails is NOT a rejection — see Validate for why.
func (g *Guard) hostResolvesPublic(ctx context.Context, fieldName, host string) error {
	// A test binary that reaches a live resolver is a test that depends on the
	// network and on whatever DNS answers that day — and, worse, one whose SSRF
	// assertions can pass for the wrong reason. Packages that exercise a guarded
	// handler install a stub in TestMain (urlguard.Default.UseResolver); this
	// turns "forgot to" from a silent flake into a failure that names the fix.
	if testing.Testing() && g.resolver == net.DefaultResolver {
		panic("urlguard: a test reached the real resolver — install a stub in TestMain, e.g. " +
			`defer urlguard.Default.UseResolver(urlguard.MapResolver{"example.com": {"93.184.216.34"}})()`)
	}

	// Detach from the CALLER's cancellation before resolving (PSY-1692).
	//
	// A lookup error is a PASS (see Validate), and a cancelled context makes
	// every lookup an error, so a caller whose context dies mid-request would
	// silently downgrade this to the literal-only check: exactly the DNS step
	// that exists to catch a NAME pointing inward. That is not theoretical.
	// net/http keeps running a handler after the client disconnects, with
	// r.Context() already cancelled, and the write paths that call this do not
	// take a context at all (GORM here is context-free), so the row still goes
	// live. Whether a value is safe to store must not depend on whether the
	// submitter held the connection open.
	//
	// The timeout below still bounds the work, so detaching cannot hang a
	// request: worst case is g.timeout on a shutdown path.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), g.timeout)
	defer cancel()

	addrs, err := g.resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil
	}
	for _, addr := range addrs {
		if !IsPublicIP(addr.IP) {
			return blockedHostError(fieldName, host)
		}
	}
	return nil
}

// isBlockedHostName reports whether host is internal on its face. Suffixes are
// matched on a label boundary (the leading dot is part of the suffix), never as
// a substring, so "notlocal.example.com" is not mistaken for a ".local" name.
func isBlockedHostName(host string) bool {
	if blockedHostNames[host] {
		return true
	}
	for _, suffix := range blockedHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func blockedHostError(fieldName, host string) error {
	return fmt.Errorf("%s must not point to a private or internal address (host %q)", fieldName, host)
}

// MapResolver is a fixed resolution table: a Resolver for tests and for any
// caller that must classify a URL without touching DNS. A host absent from the
// map resolves to nothing, which the guard treats as unresolvable.
type MapResolver map[string][]string

// LookupIPAddr implements Resolver.
func (m MapResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	raw, ok := m[strings.ToLower(host)]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	addrs := make([]net.IPAddr, 0, len(raw))
	for _, s := range raw {
		ip := net.ParseIP(s)
		if ip == nil {
			return nil, fmt.Errorf("urlguard: MapResolver has invalid address %q for host %q", s, host)
		}
		addrs = append(addrs, net.IPAddr{IP: ip})
	}
	return addrs, nil
}
