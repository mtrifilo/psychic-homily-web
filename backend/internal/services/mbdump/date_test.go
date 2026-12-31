package mbdump

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDate_BeforeIsMusicBrainzsOrder(t *testing.T) {
	inOrder := []Date{{2025, 12, 31}, {2026, 1, 5}, {2026, 1, 6}, {2026, 1, 0}, {2026, 2, 1}, {2026, 0, 0}, {2027, 0, 0}, {}}
	for i, a := range inOrder {
		for j, b := range inOrder {
			assert.Equal(t, i < j, a.Before(b), "%v before %v", a, b)
		}
	}
}

func TestParseDate(t *testing.T) {
	for _, tc := range []struct {
		fields          [3]string
		want, precision string
	}{
		{[3]string{"2026", "3", "14"}, "2026-03-14", FullDate},
		{[3]string{"2026", "3", null}, "2026-03", MonthOnly},
		{[3]string{"2026", null, null}, "2026", YearOnly},
		{[3]string{"2026", null, "14"}, "2026", YearOnly},
		{[3]string{null, "3", "14"}, "", NoDate},
		{[3]string{"2026", "2", "30"}, "2026-02", MonthOnly},
		{[3]string{"2024", "2", "29"}, "2024-02-29", FullDate},
	} {
		got, err := parseDate([][]byte{[]byte(tc.fields[0]), []byte(tc.fields[1]), []byte(tc.fields[2])})
		require.NoError(t, err)
		assert.Equal(t, []string{tc.want, tc.precision}, []string{got.String(), got.Precision()}, tc.fields)
	}
	for _, bad := range [][3]string{{"x", "1", "1"}, {"2026", "13", "1"}, {"2026", "1", "32"}, {"-1", null, null}} {
		_, err := parseDate([][]byte{[]byte(bad[0]), []byte(bad[1]), []byte(bad[2])})
		assert.Error(t, err, bad)
	}
}
