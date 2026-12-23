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
			assertSameNumbers(t, row.Send, row.Stored)
			assertSameAfterChange(t, row)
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
	const (
		noName        = "it sends no name"
		refusedName   = "normalize refuses its name"
		ignoredChange = "the API ignores the name or type its change sends"
		otherValue    = "the API stores another value"
		changedValue  = "its change stores another value"
	)

	expected := map[string]string{
		"name-relative-dot":           refusedName,
		"name-space":                  refusedName,
		"name-label-64":               refusedName,
		"root-absent":                 noName,
		"https-priority-apart":        otherValue,
		"txt-outer-quotes":            otherValue,
		"txt-spaces":                  otherValue,
		"txt-tab-before":              otherValue,
		"txt-tab-after":               otherValue,
		"txt-break-before":            otherValue,
		"txt-break-after":             otherValue,
		"change-name":                 ignoredChange,
		"change-type":                 ignoredChange,
		"change-txt-quote-and-spaces": changedValue,
		"change-https-value-bare":     changedValue,
		"change-https-priority":       changedValue,
	}

	for _, row := range cases.All() {
		if row.Kind != cases.Never {
			continue
		}

		t.Run(row.Name, func(t *testing.T) {
			reasons := map[string]bool{
				noName:        sendsNoName(row),
				refusedName:   refusesName(row),
				ignoredChange: ignoresNameOrType(row),
				otherValue:    storesAnotherValue(row.Send, row.Stored),
				changedValue:  changeStoresAnotherValue(row),
			}

			var held []string
			for reason, holds := range reasons {
				if holds {
					held = append(held, reason)
				}
			}

			assert.Equal(t, []string{expected[row.Name]}, held)
		})
	}
}

func assertSameAfterChange(t *testing.T, row cases.Case) {
	t.Helper()

	if row.Change == nil || row.Change.Status != http.StatusAccepted {
		return
	}

	assert.False(t, changeStoresAnotherValue(row), "the change stores another value")
	assertSameNumbers(t, row.Change.Send, row.Change.Stored)

	for _, field := range []string{"name", "record_type", "ttl"} {
		if _, sent := row.Change.Send[field]; !sent {
			assert.Equal(t, row.Stored[field], row.Change.Stored[field], "the change stores another %s", field)
		}
	}
}

func assertSameNumbers(t *testing.T, sent, stored map[string]any) {
	t.Helper()

	for _, field := range []string{"record_type", "ttl", "priority", "weight", "port", "flags"} {
		if number, ok := sent[field].(int); ok {
			assert.Equal(t, number, stored[field], field)
		}
	}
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

// ignoresNameOrType holds when a change asks for another name or type and the record keeps its own.
func ignoresNameOrType(row cases.Case) bool {
	if row.Change == nil {
		return false
	}

	before, after := row.Stored, row.Change.Stored
	name, _ := text(before, "name")
	sentName, asksName := text(row.Change.Send, "name")
	sentType, asksType := row.Change.Send["record_type"]
	asksAnother := asksName && !normalize.SameName(cases.Zone, sentName, name) || asksType && sentType != before["record_type"]

	return asksAnother && after["name"] == before["name"] && after["record_type"] == before["record_type"]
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
