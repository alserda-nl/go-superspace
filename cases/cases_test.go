package cases_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/cases"
)

func TestAll_RowsAreComplete(t *testing.T) {
	rows := cases.All()

	names := map[string]bool{}
	kinds := map[cases.Kind]int{}
	for _, row := range rows {
		names[row.Name] = true
		kinds[row.Kind]++
	}

	require.Len(t, rows, 82)
	assert.Len(t, names, 82)
	assert.Equal(t, 68, kinds[cases.Sent])
	assert.Equal(t, 14, kinds[cases.Never])

	for _, row := range rows {
		t.Run(row.Name, func(t *testing.T) {
			sent := fmt.Sprint(row.Send["name"], " ", row.Send["value"])

			assert.Contains(t, sent, "probe")
			assertAnswer(t, row)
			assertChange(t, row.Change)
		})
	}
}

func assertAnswer(t *testing.T, row cases.Case) {
	t.Helper()

	switch row.Status {
	case http.StatusOK:
		for _, key := range []string{"record_type", "name", "value", "ttl"} {
			assert.Contains(t, row.Stored, key)
		}
		assert.Empty(t, row.Errors)
	case http.StatusUnprocessableEntity:
		assert.NotEmpty(t, row.Errors)
		assert.Empty(t, row.Stored)
	default:
		assert.Failf(t, "unexpected status", "%d", row.Status)
	}
}

func assertChange(t *testing.T, change *cases.Change) {
	t.Helper()

	if change != nil && change.Status == http.StatusAccepted {
		assert.NotEmpty(t, change.Stored)
	}
}
