package fakesuperspace_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/cases"
	"github.com/alserda-nl/go-superspace/fakesuperspace"
)

func TestFake_AnswersEveryCase(t *testing.T) {
	for _, c := range cases.All() {
		t.Run(c.Name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone(cases.Zone)

			status, answer := send(t, fake, http.MethodPost, recordsPath(zone.ID), c.Send)

			require.Equal(t, c.Status, status)
			if c.Status != http.StatusOK {
				assert.Equal(t, anySlice(c.Errors), answer["errors"])
				assert.Equal(t, c.Code, stringOr(answer["code"], ""))
				return
			}
			created := answer["dns_record"]
			assertHolds(t, c.Stored, created)
			assert.Equal(t, created, readRecord(t, fake, zone.ID, created))
			assert.Contains(t, readZoneRecords(t, fake, zone.ID), created)
			if c.Change != nil {
				assertChange(t, fake, zone.ID, created, *c.Change)
			}
		})
	}
}

func zonePath(zoneID string) string {
	return "/api/dns_zones/" + zoneID
}

func recordsPath(zoneID string) string {
	return zonePath(zoneID) + "/records"
}

func recordPath(zoneID, recordID string) string {
	return recordsPath(zoneID) + "/" + recordID
}

// call sends one request with key as a Bearer key, if any, and returns the response and its body.
func call(t *testing.T, fake *fakesuperspace.Server, method, path, key, body string) (*http.Response, string) {
	t.Helper()

	authorization := ""
	if key != "" {
		authorization = "Bearer " + key
	}

	return callAs(t, fake, method, path, authorization, body)
}

// callAs sends one request with authorization as its Authorization header, if any.
func callAs(t *testing.T, fake *fakesuperspace.Server, method, path, authorization, body string) (*http.Response, string) {
	t.Helper()

	header := http.Header{}
	if authorization != "" {
		header.Set("Authorization", authorization)
	}

	return callWith(t, fake, method, path, header, body)
}

// callWith sends one request with header as its headers.
func callWith(t *testing.T, fake *fakesuperspace.Server, method, path string, header http.Header, body string) (*http.Response, string) {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), method, fake.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	request.Header = header

	response, err := fake.Client().Do(request)
	require.NoError(t, err)
	defer func() { assert.NoError(t, response.Body.Close()) }()

	answer, err := io.ReadAll(response.Body)
	require.NoError(t, err)

	return response, string(answer)
}

// send sends record as a create or a change does, with the fake's key.
func send(t *testing.T, fake *fakesuperspace.Server, method, path string, record map[string]any) (int, map[string]any) {
	t.Helper()

	body, err := json.Marshal(map[string]any{"dns_record": record})
	require.NoError(t, err)

	response, answer := call(t, fake, method, path, fakesuperspace.APIKey, string(body))

	return response.StatusCode, decode(t, answer)
}

// create creates record with the fake's key, requires a 200 and returns the record as answered.
func create(t *testing.T, fake *fakesuperspace.Server, zoneID string, record map[string]any) map[string]any {
	t.Helper()

	status, answer := send(t, fake, http.MethodPost, recordsPath(zoneID), record)
	require.Equal(t, http.StatusOK, status, answer)

	created, ok := answer["dns_record"].(map[string]any)
	require.True(t, ok)

	return created
}

// read gets path with the fake's key and requires a 200.
func read(t *testing.T, fake *fakesuperspace.Server, path string) map[string]any {
	t.Helper()

	response, answer := call(t, fake, http.MethodGet, path, fakesuperspace.APIKey, "")
	require.Equal(t, http.StatusOK, response.StatusCode, answer)

	return decode(t, answer)
}

func decode(t *testing.T, answer string) map[string]any {
	t.Helper()

	if answer == "" {
		return nil
	}

	var decoded map[string]any
	require.NoError(t, json.Unmarshal([]byte(answer), &decoded))

	return decoded
}

// idOf returns the ID of a decoded record or zone.
func idOf(t *testing.T, object any) string {
	t.Helper()

	fields, ok := object.(map[string]any)
	require.True(t, ok, "not an object: %v", object)

	return stringOr(fields["id"], "")
}

func readRecord(t *testing.T, fake *fakesuperspace.Server, zoneID string, created any) any {
	t.Helper()

	return read(t, fake, recordPath(zoneID, idOf(t, created)))["dns_record"]
}

func readZoneRecords(t *testing.T, fake *fakesuperspace.Server, zoneID string) []any {
	t.Helper()

	zone, ok := read(t, fake, zonePath(zoneID))["dns_zone"].(map[string]any)
	require.True(t, ok)

	records, ok := zone["records"].([]any)
	require.True(t, ok)

	return records
}

// assertHolds requires every field of expected in actual, and null for each field only some types have that it lacks.
func assertHolds(t *testing.T, expected map[string]any, actual any) {
	t.Helper()

	encoded, err := json.Marshal(expected)
	require.NoError(t, err)

	fields, ok := actual.(map[string]any)
	require.True(t, ok, "not an object: %v", actual)

	wanted := decode(t, string(encoded))
	for name, value := range wanted {
		require.Contains(t, fields, name)
		assert.Equal(t, value, fields[name], name)
	}

	for _, name := range []string{"priority", "weight", "port", "flags", "record_tag"} {
		if _, listed := wanted[name]; !listed {
			assert.Nil(t, fields[name], name)
		}
	}
}

func assertChange(t *testing.T, fake *fakesuperspace.Server, zoneID string, created any, change cases.Change) {
	t.Helper()

	status, answer := send(t, fake, http.MethodPatch, recordPath(zoneID, idOf(t, created)), change.Send)

	require.Equal(t, change.Status, status)
	actual := readRecord(t, fake, zoneID, created)
	if change.Status != http.StatusAccepted {
		assert.Equal(t, anySlice(change.Errors), answer["errors"])
		assert.NotContains(t, answer, "code")
		assert.Equal(t, created, actual)

		return
	}
	assert.Nil(t, answer)
	assertHolds(t, change.Stored, actual)
}

func anySlice(texts []string) []any {
	converted := make([]any, 0, len(texts))
	for _, text := range texts {
		converted = append(converted, text)
	}

	return converted
}

func stringOr(value any, fallback string) string {
	if text, ok := value.(string); ok {
		return text
	}

	return fallback
}
