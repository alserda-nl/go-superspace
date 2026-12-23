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

	require.Len(t, rows, 86)
	assert.Len(t, names, 86)
	assert.Equal(t, 70, kinds[cases.Sent])
	assert.Equal(t, 16, kinds[cases.Never])

	for _, row := range rows {
		t.Run(row.Name, func(t *testing.T) {
			sent := fmt.Sprint(row.Send["name"], " ", row.Send["value"])

			assert.Contains(t, sent, "probe")
			assertFields(t, row)
			assertAnswer(t, row)
			assertChange(t, row.Change)
		})
	}
}

func assertAnswer(t *testing.T, row cases.Case) {
	t.Helper()

	switch row.Status {
	case http.StatusOK:
		assertStored(t, row.Stored)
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

	if change == nil {
		return
	}

	switch change.Status {
	case http.StatusAccepted:
		assertStored(t, change.Stored)
		assert.Empty(t, change.Errors)
	case http.StatusUnprocessableEntity:
		assert.NotEmpty(t, change.Errors)
		assert.Empty(t, change.Stored)
	default:
		assert.Failf(t, "unexpected status of the change", "%d", change.Status)
	}
}

func assertStored(t *testing.T, stored map[string]any) {
	t.Helper()

	for _, key := range []string{"record_type", "name", "value", "ttl"} {
		assert.Contains(t, stored, key)
	}
}

// assertFields fails on a field the API does not have, so that a misspelled one does not pass as absent.
func assertFields(t *testing.T, row cases.Case) {
	t.Helper()

	known := []string{"record_type", "name", "value", "ttl", "priority", "weight", "port", "flags", "record_tag", "comment"}
	sets := []map[string]any{row.Send, row.Stored}
	if row.Change != nil {
		sets = append(sets, row.Change.Send, row.Change.Stored)
	}

	for _, fields := range sets {
		for name := range fields {
			// The row unknown-field sends this one on purpose.
			if name != "bogus" {
				assert.Contains(t, known, name)
			}
		}
	}
}
