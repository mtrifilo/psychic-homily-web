package shared

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestShowDisplayTitle(t *testing.T) {
	cases := []struct {
		name    string
		title   string
		bill    []string
		billCap int
		want    string
	}{
		{"a title wins over the bill", "  Real Title ", []string{"A"}, 3, "Real Title"},
		{"an untitled show is its bill", "", []string{"A", "B"}, 3, "A, B"},
		{"a whitespace title is no title", "   ", []string{"A"}, 3, "A"},
		{"a bill at the cap is named in full", "", []string{"A", "B", "C"}, 3, "A, B, C"},
		{"a bill past the cap counts the rest", "", []string{"A", "B", "C", "D", "E"}, 3, "A, B, C +2 more"},
		{"no cap names the whole bill", "", []string{"A", "B", "C", "D"}, 0, "A, B, C, D"},
		{"blank names are not acts", "", []string{"", " A ", "  "}, 3, "A"},
		{"blank names do not count toward the cap", "", []string{"A", " ", "B", "C"}, 3, "A, B, C"},
		{"neither title nor bill", "", nil, 3, UntitledShow},
		{"a bill of blanks is no bill", "", []string{"", "  "}, 3, UntitledShow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ShowDisplayTitle(tc.title, tc.bill, tc.billCap))
		})
	}
}
