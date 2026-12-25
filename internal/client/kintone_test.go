package client

import (
	"testing"

	"github.com/kintone-labs/go-kintone"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRawRecord(t *testing.T) {
	t.Parallel()
	cases := []struct {
		title    string
		id       uint64
		fields   map[string]any
		expected string
	}{
		{
			title:    "IDOnly",
			id:       1,
			fields:   map[string]any{},
			expected: `{"$id":{"type":"__ID__","value":"1"}}`,
		},
		{
			title:  "WithFields",
			id:     42,
			fields: map[string]any{"名前": kintone.SingleLineTextField("foo")},
			expected: `{
				"$id":{"type":"__ID__","value":"42"},
				"名前":{"type":"SINGLE_LINE_TEXT","value":"foo"}
			}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			record := kintone.NewRecordWithId(tc.id, tc.fields)
			c := &KintoneClient{}

			actual, err := c.GetRawRecord(record)
			require.NoError(t, err)
			assert.JSONEq(t, tc.expected, string(actual))
			// the caller's record must not be modified
			assert.NotContains(t, record.Fields, "$id")
		})
	}
}
