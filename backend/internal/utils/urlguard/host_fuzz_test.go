package urlguard

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"net"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// spellingAddresses are the internal addresses FuzzParseHostIP spells.
var spellingAddresses = []string{
	"127.0.0.1", "169.254.169.254", "0.0.0.0", "10.0.0.5", "172.16.0.1",
	"192.168.1.1", "100.64.0.1", "192.0.0.192", "127.0.0.0", "255.255.255.255",
}

// styleBytes hands out the fuzzer's choices one at a time, and zeros once they
// run out, so every input is a complete spelling.
type styleBytes struct{ rest []byte }

func (s *styleBytes) pick(n int) int {
	if len(s.rest) == 0 {
		return 0
	}
	b := s.rest[0]
	s.rest = s.rest[1:]
	return int(b) % n
}

// spellAddress writes ip in the URL parser's IPv4 grammar: one to four numeric
// parts, the last filling the remaining bytes, each in decimal, octal or hex
// with any number of leading zeros.
func spellAddress(ip net.IP, style *styleBytes) string {
	addr := binary.BigEndian.Uint32(ip.To4())
	count := 1 + style.pick(4)
	parts := make([]string, count)
	for i := range parts {
		value := uint64(addr >> (8 * (3 - i)) & 0xff)
		if i == count-1 {
			value = uint64(addr) & (1<<(8*(4-i)) - 1)
		}
		base := style.pick(5)
		zeros := strings.Repeat("0", style.pick(4))
		switch base {
		case 0:
			parts[i] = strconv.FormatUint(value, 10)
		case 1:
			parts[i] = "0" + zeros + strconv.FormatUint(value, 8)
		case 2:
			parts[i] = "0x" + zeros + strconv.FormatUint(value, 16)
		case 3:
			parts[i] = "0X" + zeros + strings.ToUpper(strconv.FormatUint(value, 16))
		case 4:
			// A hex part with no digits is zero.
			if value == 0 {
				parts[i] = "0x"
			} else {
				parts[i] = "0x" + strconv.FormatUint(value, 16)
			}
		}
	}
	return strings.Join(parts, ".")
}

// foldedFullStops and ignoredCodePoints are what the parser's IDNA step maps to
// "." and to nothing.
var (
	foldedFullStops   = []string{".", "\u3002", "\uff0e", "\uff61"}
	ignoredCodePoints = []string{"\u00ad", "\u200b", "\u2060", "\ufe0f"}
)

// dressHost rewrites an ASCII host in code points the parser's IDNA step folds
// back to it, optionally percent-encoded and with a final full stop.
func dressHost(host string, style *styleBytes) string {
	var out strings.Builder
	write := func(s string) {
		if style.pick(4) == 3 {
			for _, b := range []byte(s) {
				fmt.Fprintf(&out, "%%%02X", b)
			}
			return
		}
		out.WriteString(s)
	}
	if style.pick(2) == 1 {
		host += "."
	}
	for _, r := range host {
		if style.pick(6) == 5 {
			write(ignoredCodePoints[style.pick(len(ignoredCodePoints))])
		}
		switch {
		case r == '.':
			write(foldedFullStops[style.pick(len(foldedFullStops))])
		case style.pick(3) == 2:
			// The fullwidth forms sit at a fixed offset from ASCII.
			write(string(r + 0xfee0))
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// FuzzParseHostIP states one rule: every spelling of an internal address is
// read as that address, and CheckLiteralHost refuses every URL that spells it.
// It parses strings only; nothing is resolved or dialed.
func FuzzParseHostIP(f *testing.F) {
	// A plain test run executes the seeds only, so they have to reach every
	// kind of spelling: a fixed pseudo-random set of choices does.
	rng := rand.New(rand.NewSource(1))
	for i := range spellingAddresses {
		f.Add(uint8(i), []byte{})
		for range 200 {
			choices := make([]byte, 64)
			rng.Read(choices)
			f.Add(uint8(i), choices)
		}
	}
	f.Fuzz(func(t *testing.T, which uint8, choices []byte) {
		want := net.ParseIP(spellingAddresses[int(which)%len(spellingAddresses)])
		style := &styleBytes{rest: choices}

		plain := spellAddress(want, style)
		if got := ParseHostIP(plain); !got.Equal(want) {
			t.Fatalf("ParseHostIP(%q) = %v, want %s", plain, got, want)
		}

		rawURL := "https://" + dressHost(plain, style) + "/x.jpg"
		_, err := CheckLiteralHost(rawURL, "Image URL")
		if err == nil {
			t.Fatalf("CheckLiteralHost(%+q) = nil for a spelling of %s, want a refusal", rawURL, want)
		}
		// url.Parse refuses ASCII percent-encoding in a host. Every other
		// spelling is refused for the address it denotes.
		if _, parseErr := url.Parse(rawURL); parseErr == nil && !strings.Contains(err.Error(), "private or internal address") {
			t.Fatalf("CheckLiteralHost(%+q), a spelling of %s: got %v, want an internal-address refusal", rawURL, want, err)
		}
	})
}
