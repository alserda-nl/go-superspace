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

func TestCases_ASentRowIsOneNormalizeLetsThrough(t *testing.T) {
	for _, row := range cases.All() {
		if row.Kind != cases.Sent {
			continue
		}

		t.Run(row.Name, func(t *testing.T) {
			assert.False(t, sendsNoName(row), "sends no name")
			assert.False(t, refusesName(row), "normalize refuses the name")
			assert.False(t, changesNameOrType(row.Change), "the change sends a name or a type")
		})
	}
}

func TestCases_ANeverRowIsRefusedOrStoredAsSomethingElse(t *testing.T) {
	for _, row := range cases.All() {
		if row.Kind != cases.Never {
			continue
		}

		t.Run(row.Name, func(t *testing.T) {
			reasons := map[string]bool{
				"it sends no name":                  sendsNoName(row),
				"normalize refuses its name":        refusesName(row),
				"its change sends a name or a type": changesNameOrType(row.Change),
				"the API stores another name":       storesAnotherName(row),
				"the API stores another value":      storesAnotherValue(row.Send, row.Stored),
				"its change stores another value":   changeStoresAnotherValue(row),
			}

			var held []string
			for reason, holds := range reasons {
				if holds {
					held = append(held, reason)
				}
			}

			assert.NotEmpty(t, held, "no reason to keep from sending %v, changed with %v", row.Send, row.Change)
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

func sendsNoName(row cases.Case) bool {
	_, ok := text(row.Send, "name")

	return !ok
}

func refusesName(row cases.Case) bool {
	name, ok := text(row.Send, "name")
	if !ok {
		return false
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

// changeStoresAnotherValue holds for an accepted change whose stored value is not the one it sent,
// or not the one the record had when the change sent none.
func changeStoresAnotherValue(row cases.Case) bool {
	if row.Change == nil || row.Change.Status != http.StatusAccepted {
		return false
	}

	asked := row.Change.Send
	if _, sent := text(asked, "value"); !sent {
		asked = row.Stored
	}

	return storesAnotherValue(asked, row.Change.Stored)
}

func text(fields map[string]any, key string) (string, bool) {
	value, ok := fields[key].(string)

	return value, ok
}

func recordType(fields map[string]any) (models.RecordType, bool) {
	number, ok := fields["record_type"].(int)

	return models.RecordType(number), ok
}
