package cases_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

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

	assert.Len(t, names, len(rows), "two rows have one name")
	assert.Equal(t, len(rows), kinds[cases.Sent]+kinds[cases.Never], "a row is neither Sent nor Never")
	assert.NotZero(t, kinds[cases.Never])

	for _, row := range rows {
		t.Run(row.Name, func(t *testing.T) {
			sent := fmt.Sprint(row.Send["name"], " ", row.Send["value"])

			assert.Contains(t, sent, cases.Label)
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
		assert.Nil(t, row.Change)
	default:
		assert.Failf(t, "unexpected status", "%d", row.Status)
	}
}

func assertChange(t *testing.T, change *cases.Change) {
	t.Helper()

	if change == nil {
		return
	}

	assert.NotEmpty(t, change.Send)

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
	sent := known

	// The row unknown-field holds the API's answer to a field it does not know.
	if row.Name == "unknown-field" {
		sent = append(slices.Clone(known), "bogus")

		assert.Contains(t, row.Send, "bogus")
	}

	assertKnown(t, sent, row.Send)
	assertKnown(t, known, row.Stored)
	if row.Change != nil {
		assertKnown(t, known, row.Change.Send)
		assertKnown(t, known, row.Change.Stored)
	}
}

func assertKnown(t *testing.T, known []string, fields map[string]any) {
	t.Helper()

	for name := range fields {
		assert.Contains(t, known, name)
	}
}
