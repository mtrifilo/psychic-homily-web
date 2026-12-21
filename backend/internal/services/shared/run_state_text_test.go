package shared

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPostgresSafeText(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		limit int
		want  string
	}{
		{"short valid text is unchanged", "db down", 100, "db down"},
		{"invalid bytes become the replacement character", "a\xffb", 100, "a�b"},
		{"a NUL byte is removed", "a\x00b", 100, "ab"},
		{"a cut inside a character backs off to its start", "ab" + "é", 3, "ab"},
		{"a cut on a character boundary keeps the character", "ab" + "é", 4, "abé"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := postgresSafeText(tc.in, tc.limit); got != tc.want {
				t.Fatalf("postgresSafeText(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
			}
		})
	}
	long := postgresSafeText(strings.Repeat("é", maxRunErrorLength), maxRunErrorLength)
	if !utf8.ValidString(long) || len(long) > maxRunErrorLength {
		t.Fatalf("a long multi-byte error must stay valid UTF-8 within %d bytes, got %d bytes", maxRunErrorLength, len(long))
	}
}
