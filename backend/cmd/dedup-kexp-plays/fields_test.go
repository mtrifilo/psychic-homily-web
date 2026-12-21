package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fill columns are named in fillColumns, the SQL, the fillValues struct
// tags and the field switch; each must name the same nine columns.
func TestFillColumns_AgreeEverywhere(t *testing.T) {
	typ := reflect.TypeOf(fillValues{})
	require.Equal(t, len(fillColumns), typ.NumField(), "one fillValues field per fill column")
	tagged := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("gorm")
		tagged[strings.TrimPrefix(tag, "column:")] = true
	}
	for _, col := range fillColumns {
		t.Run(col, func(t *testing.T) {
			assert.True(t, isFillColumn(col))
			assert.True(t, tagged[col], "a fillValues field scans it")
			assert.Contains(t, fillColumnsSQL, col, "the SQL selects it")
			var f fillValues
			f.set(col, "v")
			require.NotNil(t, f.get(col))
			assert.Equal(t, "v", *f.get(col))
			for _, other := range fillColumns {
				if other != col {
					assert.Nil(t, f.get(other), "set touches only its own column")
				}
			}
		})
	}
	for _, col := range mbColumns {
		assert.Contains(t, fillColumns, col)
	}
	assert.False(t, isFillColumn("dedup_key"))
	assert.Equal(t, len(fillColumns), strings.Count(fillColumnsSQL, "p."), "the SQL selects no other column")
}
