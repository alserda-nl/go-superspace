package fakesuperspace_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

func TestFake_RefusesAWrongKey(t *testing.T) {
	tests := []struct {
		name string
		key  string
	}{
		{
			name: "no key",
			key:  "",
		},
		{
			name: "another key",
			key:  "another-key",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)

			response, answer := call(t, fake, http.MethodGet, "/api/dns_zones", test.key, "")

			assert.Equal(t, http.StatusUnauthorized, response.StatusCode)
			assert.Equal(t, `Token realm="Application"`, response.Header.Get("WWW-Authenticate"))
			assert.Contains(t, response.Header.Get("Content-Type"), "text/plain")
			assert.Equal(t, "HTTP Token: Access denied.", answer)
		})
	}
}

func TestFake_AnUnknownPathIsAJSON404(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")

	tests := []struct {
		name   string
		method string
		path   string
	}{
		{
			name:   "outside the API",
			method: http.MethodGet,
			path:   "/dns_zones",
		},
		{
			name:   "an unknown collection",
			method: http.MethodGet,
			path:   "/api/domains",
		},
		{
			name:   "the list of a zone's records",
			method: http.MethodGet,
			path:   recordsPath(zone.ID),
		},
		{
			name:   "a method a zone does not take",
			method: http.MethodDelete,
			path:   zonePath(zone.ID),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, answer := call(t, fake, test.method, test.path, fakesuperspace.APIKey, "")

			assert.Equal(t, http.StatusNotFound, response.StatusCode)
			assert.JSONEq(t, `{"status": 404, "error": "Not Found"}`, answer)
		})
	}
}

func TestFake_AnUnknownIDIsAnEmpty404(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	unknown := "ffffffff-0000-4000-8000-ffffffffffff"

	tests := []struct {
		name   string
		method string
		path   string
	}{
		{
			name:   "read a zone",
			method: http.MethodGet,
			path:   zonePath(unknown),
		},
		{
			name:   "create in a zone",
			method: http.MethodPost,
			path:   recordsPath(unknown),
		},
		{
			name:   "read a record",
			method: http.MethodGet,
			path:   recordPath(zone.ID, unknown),
		},
		{
			name:   "change a record",
			method: http.MethodPatch,
			path:   recordPath(zone.ID, unknown),
		},
		{
			name:   "delete a record",
			method: http.MethodDelete,
			path:   recordPath(zone.ID, unknown),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, answer := call(t, fake, test.method, test.path, fakesuperspace.APIKey, "")

			assert.Equal(t, http.StatusNotFound, response.StatusCode)
			assert.Equal(t, "text/html", response.Header.Get("Content-Type"))
			assert.Empty(t, answer)
		})
	}
}

func TestFake_ABodyWithoutTheWrapperIsA400(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := fake.SeedRecord(zone.ID, models.Record{
		Name:  "www",
		Value: "192.0.2.1",
		TTL:   300,
	})

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{
			name:   "create with bare fields",
			method: http.MethodPost,
			path:   recordsPath(zone.ID),
			body:   `{"name": "a", "value": "192.0.2.1"}`,
		},
		{
			name:   "create without a body",
			method: http.MethodPost,
			path:   recordsPath(zone.ID),
			body:   "",
		},
		{
			name:   "change with bare fields",
			method: http.MethodPatch,
			path:   recordPath(zone.ID, record.ID),
			body:   `{"ttl": 600}`,
		},
		{
			name:   "change with text for a body",
			method: http.MethodPatch,
			path:   recordPath(zone.ID, record.ID),
			body:   "ttl=600",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, answer := call(t, fake, test.method, test.path, fakesuperspace.APIKey, test.body)

			assert.Equal(t, http.StatusBadRequest, response.StatusCode)
			assert.JSONEq(t, `{"status": 400, "error": "Bad Request"}`, answer)
		})
	}
}

func TestFake_ADeleteTwiceIsNotFound(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := fake.SeedRecord(zone.ID, models.Record{
		Name:  "www",
		Value: "192.0.2.1",
		TTL:   300,
	})

	first, firstAnswer := call(t, fake, http.MethodDelete, recordPath(zone.ID, record.ID), fakesuperspace.APIKey, "")
	second, _ := call(t, fake, http.MethodDelete, recordPath(zone.ID, record.ID), fakesuperspace.APIKey, "")

	assert.Equal(t, http.StatusAccepted, first.StatusCode)
	assert.Empty(t, firstAnswer)
	assert.Equal(t, http.StatusNotFound, second.StatusCode)
	assert.Empty(t, readZoneRecords(t, fake, zone.ID))
}

func TestFake_ARedirectsRecordRefusesAChangeAndADelete(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := fake.SeedRecord(zone.ID, models.Record{
		Name:  "www",
		Value: "192.0.2.1",
		TTL:   300,
	})
	fake.LockForRedirect(zone.ID, record.ID)
	before := read(t, fake, recordPath(zone.ID, record.ID))
	refusal := `{"errors": ["This record is managed by a domain redirect."], "code": "record_managed_by_redirect"}`

	tests := []struct {
		name   string
		method string
		body   string
	}{
		{
			name:   "change",
			method: http.MethodPatch,
			body:   `{"dns_record": {"ttl": 600}}`,
		},
		{
			name:   "delete",
			method: http.MethodDelete,
			body:   "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, answer := call(t, fake, test.method, recordPath(zone.ID, record.ID), fakesuperspace.APIKey, test.body)

			assert.Equal(t, http.StatusUnprocessableEntity, response.StatusCode)
			assert.JSONEq(t, refusal, answer)
			assert.Equal(t, before, read(t, fake, recordPath(zone.ID, record.ID)))
		})
	}
}

func TestFake_TheSameRecordTwiceIsTwoRecords(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := map[string]any{"record_type": 0, "name": "www", "value": "192.0.2.1", "ttl": 300}

	firstStatus, first := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)
	secondStatus, second := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)

	require.Equal(t, http.StatusOK, firstStatus)
	require.Equal(t, http.StatusOK, secondStatus)
	assert.NotEqual(t, idOf(t, first["dns_record"]), idOf(t, second["dns_record"]))
	assert.Len(t, readZoneRecords(t, fake, zone.ID), 2)
}

func TestFake_TwoTypesOnOneName(t *testing.T) {
	address := map[string]any{"record_type": 0, "name": "www", "value": "192.0.2.1"}
	text := map[string]any{"record_type": 3, "name": "www", "value": "text"}
	mail := map[string]any{"record_type": 4, "name": "www", "value": "mail.example.org", "priority": 10}
	alias := map[string]any{"record_type": 2, "name": "www", "value": "target.example.org"}

	tests := []struct {
		name     string
		first    map[string]any
		second   map[string]any
		expected int
	}{
		{
			name:     "a CNAME beside an A",
			first:    address,
			second:   alias,
			expected: http.StatusUnprocessableEntity,
		},
		{
			name:     "a CNAME beside a TXT",
			first:    text,
			second:   alias,
			expected: http.StatusUnprocessableEntity,
		},
		{
			name:     "a CNAME beside an MX",
			first:    mail,
			second:   alias,
			expected: http.StatusUnprocessableEntity,
		},
		{
			name:     "an A beside a CNAME",
			first:    alias,
			second:   address,
			expected: http.StatusUnprocessableEntity,
		},
		{
			name:     "a TXT beside a CNAME",
			first:    alias,
			second:   text,
			expected: http.StatusUnprocessableEntity,
		},
		{
			name:     "a second CNAME",
			first:    alias,
			second:   alias,
			expected: http.StatusOK,
		},
		{
			name:     "a TXT beside an A",
			first:    address,
			second:   text,
			expected: http.StatusOK,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			status, _ := send(t, fake, http.MethodPost, recordsPath(zone.ID), test.first)
			require.Equal(t, http.StatusOK, status)

			actual, answer := send(t, fake, http.MethodPost, recordsPath(zone.ID), test.second)

			require.Equal(t, test.expected, actual)
			if test.expected != http.StatusOK {
				assert.Equal(t, []any{"The record with the same name already exists.\r"}, answer["errors"])
			}
		})
	}
}

func TestFake_RefusesADotAsAliasOrNameServer(t *testing.T) {
	tests := []struct {
		name       string
		recordType models.RecordType
	}{
		{
			name:       "CNAME",
			recordType: models.TypeCNAME,
		},
		{
			name:       "NS",
			recordType: models.TypeNS,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			record := map[string]any{"record_type": test.recordType, "name": "www", "value": "."}

			status, answer := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)

			assert.Equal(t, http.StatusUnprocessableEntity, status)
			assert.Equal(t, []any{". is not a valid hostname.\r"}, answer["errors"])
		})
	}
}

func TestFake_AChangeMovesUpdatedAtOnlyWhenSomethingChanged(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	seededAt := time.Unix(0, 0).UTC()
	record := fake.SeedRecord(zone.ID, models.Record{
		Name:      "www",
		Value:     "192.0.2.1",
		TTL:       300,
		UpdatedAt: seededAt,
	})

	tests := []struct {
		name     string
		change   map[string]any
		expected bool
	}{
		{
			name:     "the TTL it has",
			change:   map[string]any{"ttl": 300},
			expected: false,
		},
		{
			name:     "a refused TTL",
			change:   map[string]any{"ttl": 1},
			expected: false,
		},
		{
			name:     "another TTL",
			change:   map[string]any{"ttl": 600},
			expected: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			send(t, fake, http.MethodPatch, recordPath(zone.ID, record.ID), test.change)

			actual := read(t, fake, recordPath(zone.ID, record.ID))["dns_record"]

			assert.Equal(t, test.expected, actual.(map[string]any)["updated_at"] != seededAt.Format(time.RFC3339))
		})
	}
}

func TestFake_AChangeKeepsAServiceValueAndItsPriorityAlike(t *testing.T) {
	tests := []struct {
		name     string
		change   map[string]any
		expected map[string]any
	}{
		{
			name:     "a priority alone",
			change:   map[string]any{"priority": 5},
			expected: map[string]any{"value": `5 . alpn="h2"`, "priority": 5},
		},
		{
			name:     "a value with a number in front",
			change:   map[string]any{"value": `3 . alpn="h3"`},
			expected: map[string]any{"value": `3 . alpn="h3"`, "priority": 3},
		},
		{
			name:     "a value without one",
			change:   map[string]any{"value": `. alpn="h3"`},
			expected: map[string]any{"value": `1 . alpn="h3"`, "priority": 1},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			create := map[string]any{"record_type": 14, "name": "www", "value": `1 . alpn="h2"`}
			_, created := send(t, fake, http.MethodPost, recordsPath(zone.ID), create)
			path := recordPath(zone.ID, idOf(t, created["dns_record"]))

			status, _ := send(t, fake, http.MethodPatch, path, test.change)

			require.Equal(t, http.StatusAccepted, status)
			assertHolds(t, test.expected, read(t, fake, path)["dns_record"])
		})
	}
}

func TestFake_KeepsARecordNoClientCanCreate(t *testing.T) {
	tests := []struct {
		name   string
		record models.Record
	}{
		{
			name: "a record with a site",
			record: models.Record{
				Type:  models.TypeCNAME,
				Name:  "www",
				Value: "target.example.org.",
				TTL:   300,
				Site:  json.RawMessage(`{"id":"0d000000-0000-4000-8000-000000000001"}`),
			},
		},
		{
			name: "a pull zone",
			record: models.Record{
				Type:  models.TypePullZone,
				Name:  "cdn",
				Value: "target",
				TTL:   1,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			seeded := fake.SeedRecord(zone.ID, test.record)

			response, answer := call(t, fake, http.MethodGet, recordPath(zone.ID, seeded.ID), fakesuperspace.APIKey, "")
			require.Equal(t, http.StatusOK, response.StatusCode)

			var actual struct {
				Record models.Record `json:"dns_record"`
			}
			require.NoError(t, json.Unmarshal([]byte(answer), &actual))
			assert.Equal(t, seeded, actual.Record)
			assert.Equal(t, test.record.Value, actual.Record.Value)
			assert.Equal(t, test.record.HasSite(), actual.Record.HasSite())
			assert.NotEmpty(t, actual.Record.ID)
			assert.False(t, actual.Record.CreatedAt.IsZero())
		})
	}
}

func TestFake_FailNextAnswersBeforeAnythingIsDone(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	fake.FailNext(http.StatusTooManyRequests, 2)
	record := map[string]any{"name": "www", "value": "192.0.2.1"}

	first, firstAnswer := call(t, fake, http.MethodGet, "/api/dns_zones", "", "")
	second, secondAnswer := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)

	assert.Equal(t, http.StatusTooManyRequests, first.StatusCode)
	assert.Empty(t, firstAnswer)
	assert.Equal(t, http.StatusTooManyRequests, second)
	assert.Nil(t, secondAnswer)
	assert.Empty(t, readZoneRecords(t, fake, zone.ID))
}

func TestFake_FailNextAfterWriteKeepsTheRecord(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	fake.FailNextAfterWrite(http.StatusServiceUnavailable, 1)
	record := map[string]any{"name": "www", "value": "192.0.2.1"}

	status, answer := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)

	assert.Equal(t, http.StatusServiceUnavailable, status)
	assert.Nil(t, answer)
	assert.Len(t, readZoneRecords(t, fake, zone.ID), 1)
}

func TestFake_KeepsTheRequestsItGot(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	fake.FailNext(http.StatusBadGateway, 1)

	call(t, fake, http.MethodGet, "/api/dns_zones?page=2", fakesuperspace.APIKey, "")
	call(t, fake, http.MethodDelete, zonePath(zone.ID), "another-key", "")
	call(t, fake, http.MethodPost, recordsPath(zone.ID), fakesuperspace.APIKey, `{}`)
	actual := fake.Requests()

	require.Len(t, actual, 3)
	assert.Equal(t, http.MethodGet, actual[0].Method)
	assert.Equal(t, "/api/dns_zones", actual[0].Path)
	assert.Equal(t, "2", actual[0].Query.Get("page"))
	assert.Nil(t, actual[0].Body)
	assert.Equal(t, http.MethodDelete, actual[1].Method)
	assert.Equal(t, zonePath(zone.ID), actual[1].Path)
	assert.Equal(t, http.MethodPost, actual[2].Method)
	assert.Equal(t, recordsPath(zone.ID), actual[2].Path)
	assert.Equal(t, []byte(`{}`), actual[2].Body)
}
