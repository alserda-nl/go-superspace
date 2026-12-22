package normalize_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/cases"
	"github.com/alserda-nl/go-superspace/models"
	"github.com/alserda-nl/go-superspace/normalize"
)

func TestCases_SentAndStoredCountAsTheSame(t *testing.T) {
	for _, row := range cases.All() {
		if row.Kind != cases.Sent || row.Status != http.StatusOK {
			continue
		}

		t.Run(row.Name, func(t *testing.T) {
			sentName, hasSentName := text(row.Send, "name")
			storedName, hasStoredName := text(row.Stored, "name")
			sentValue, hasSentValue := text(row.Send, "value")
			storedValue, hasStoredValue := text(row.Stored, "value")
			storedType, hasStoredType := recordType(row.Stored)
			require.True(t, hasSentName && hasStoredName && hasSentValue && hasStoredValue && hasStoredType)

			_, err := normalize.Name(cases.Zone, sentName)

			assert.NoError(t, err)
			assert.True(t, normalize.SameName(cases.Zone, sentName, storedName), "name %q and %q", sentName, storedName)
			assert.True(t, normalize.SameValue(storedType, sentValue, storedValue), "value %q and %q", sentValue, storedValue)
			assertSameChangedValue(t, row.Change)
		})
	}
}

func TestCases_ANeverRowIsOneWeCannotSend(t *testing.T) {
	for _, row := range cases.All() {
		if row.Kind != cases.Never {
			continue
		}

		t.Run(row.Name, func(t *testing.T) {
			cannotSend := refusesName(row) ||
				changesNameOrType(row.Change) ||
				storesAnotherName(row) ||
				storesAnotherValue(row.Send, row.Stored) ||
				changeStoresAnotherValue(row.Change)

			assert.True(t, cannotSend)
		})
	}
}

func assertSameChangedValue(t *testing.T, change *cases.Change) {
	t.Helper()

	if change == nil || change.Status != http.StatusAccepted {
		return
	}

	sent, ok := text(change.Send, "value")
	if !ok {
		return
	}

	stored, hasStored := text(change.Stored, "value")
	storedType, hasType := recordType(change.Stored)

	require.True(t, hasStored && hasType)
	assert.True(t, normalize.SameValue(storedType, sent, stored), "changed value %q and %q", sent, stored)
}

// refusesName also holds for a row that sends no name.
func refusesName(row cases.Case) bool {
	name, ok := text(row.Send, "name")
	if !ok {
		return true
	}

	_, err := normalize.Name(cases.Zone, name)

	return err != nil
}

func changesNameOrType(change *cases.Change) bool {
	if change == nil {
		return false
	}

	_, name := change.Send["name"]
	_, kind := change.Send["record_type"]

	return name || kind
}

func storesAnotherName(row cases.Case) bool {
	sent, hasSent := text(row.Send, "name")
	stored, hasStored := text(row.Stored, "name")

	return hasSent && hasStored && !normalize.SameName(cases.Zone, sent, stored)
}

func storesAnotherValue(send, stored map[string]any) bool {
	sentValue, hasSent := text(send, "value")
	storedValue, hasStored := text(stored, "value")
	storedType, hasType := recordType(stored)

	return hasSent && hasStored && hasType && !normalize.SameValue(storedType, sentValue, storedValue)
}

func changeStoresAnotherValue(change *cases.Change) bool {
	return change != nil && storesAnotherValue(change.Send, change.Stored)
}

func text(fields map[string]any, key string) (string, bool) {
	value, ok := fields[key].(string)

	return value, ok
}

func recordType(fields map[string]any) (models.RecordType, bool) {
	number, ok := fields["record_type"].(int)

	return models.RecordType(number), ok
}
