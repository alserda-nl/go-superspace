package fakesuperspace_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// seedAddress seeds an A record for a test that does not look at what the record holds.
func seedAddress(fake *fakesuperspace.Server, zoneID string) models.Record {
	return fake.SeedRecord(zoneID, models.Record{
		Name:  "www",
		Value: "192.0.2.1",
		TTL:   300,
	})
}

func TestFake_RefusesAWrongKey(t *testing.T) {
	tests := []struct {
		name          string
		authorization string
	}{
		{
			name:          "no key",
			authorization: "",
		},
		{
			name:          "another key",
			authorization: "Bearer another-key",
		},
		{
			name:          "the key without Bearer",
			authorization: fakesuperspace.APIKey,
		},
		{
			name:          "the key as a token",
			authorization: "Token " + fakesuperspace.APIKey,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)

			response, answer := callAs(t, fake, http.MethodGet, "/api/dns_zones", test.authorization, "")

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
		{
			name:   "a doubled slash",
			method: http.MethodGet,
			path:   "/api//dns_zones",
		},
		{
			name:   "a slash at the end",
			method: http.MethodGet,
			path:   "/api/dns_zones/",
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

func TestFake_APathThatStepsUpReachesNoRecord(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	other := fake.SeedZone("example.org")
	record := seedAddress(fake, other.ID)
	path := recordPath(zone.ID, "../../"+other.ID+"/records/"+record.ID)

	response, answer := call(t, fake, http.MethodDelete, path, fakesuperspace.APIKey, "")

	assert.Equal(t, http.StatusNotFound, response.StatusCode)
	assert.JSONEq(t, `{"status": 404, "error": "Not Found"}`, answer)
	assert.Len(t, readZoneRecords(t, fake, other.ID), 1)
	assert.Len(t, fake.Requests(), 2)
}

func TestFake_ReadsAnEscapedIDAsAnID(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	path := recordPath(zone.ID, url.PathEscape("../../"+zone.ID))

	response, answer := call(t, fake, http.MethodGet, path, fakesuperspace.APIKey, "")

	assert.Equal(t, http.StatusNotFound, response.StatusCode)
	assert.Equal(t, "text/html", response.Header.Get("Content-Type"))
	assert.Empty(t, answer)
	assert.Equal(t, path, fake.Requests()[0].Path)
}

func TestFake_AnUnknownIDIsAnEmpty404(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	elsewhere := seedAddress(fake, fake.SeedZone("example.org").ID)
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
		{
			name:   "read a record in an unknown zone",
			method: http.MethodGet,
			path:   recordPath(unknown, elsewhere.ID),
		},
		{
			name:   "read a record through another zone",
			method: http.MethodGet,
			path:   recordPath(zone.ID, elsewhere.ID),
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
	record := seedAddress(fake, zone.ID)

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
		{
			name:   "change with null in the wrapper",
			method: http.MethodPatch,
			path:   recordPath(zone.ID, record.ID),
			body:   `{"dns_record": null}`,
		},
		{
			name:   "change with a list in the wrapper",
			method: http.MethodPatch,
			path:   recordPath(zone.ID, record.ID),
			body:   `{"dns_record": []}`,
		},
		{
			name:   "change with the wrapper in capitals",
			method: http.MethodPatch,
			path:   recordPath(zone.ID, record.ID),
			body:   `{"DNS_RECORD": {"ttl": 600}}`,
		},
		{
			name:   "change with text after the body",
			method: http.MethodPatch,
			path:   recordPath(zone.ID, record.ID),
			body:   `{"dns_record": {"ttl": 600}} more`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, answer := call(t, fake, test.method, test.path, fakesuperspace.APIKey, test.body)

			assert.Equal(t, http.StatusBadRequest, response.StatusCode)
			assert.Equal(t, "application/json; charset=utf-8", response.Header.Get("Content-Type"))
			assert.JSONEq(t, `{"status": 400, "error": "Bad Request"}`, answer)
		})
	}
}

func TestFake_TakesTheWrapperBesideAnotherKey(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	body := `{"dns_record": {"name": "www", "value": "192.0.2.1"}, "other": 1}`

	response, _ := call(t, fake, http.MethodPost, recordsPath(zone.ID), fakesuperspace.APIKey, body)

	assert.Equal(t, http.StatusOK, response.StatusCode)
	assert.Len(t, readZoneRecords(t, fake, zone.ID), 1)
}

func TestFake_ADeleteTwiceIsNotFound(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := seedAddress(fake, zone.ID)

	first, firstAnswer := call(t, fake, http.MethodDelete, recordPath(zone.ID, record.ID), fakesuperspace.APIKey, "")
	second, _ := call(t, fake, http.MethodDelete, recordPath(zone.ID, record.ID), fakesuperspace.APIKey, "")

	assert.Equal(t, http.StatusAccepted, first.StatusCode)
	assert.Empty(t, firstAnswer)
	assert.Equal(t, http.StatusNotFound, second.StatusCode)
	assert.Empty(t, readZoneRecords(t, fake, zone.ID))
}

func TestFake_ADeleteAndALockTouchOnlyTheirRecord(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	kept, locked, deleted := seedAddress(fake, zone.ID), seedAddress(fake, zone.ID), seedAddress(fake, zone.ID)
	fake.LockForRedirect(zone.ID, locked.ID)

	removed, _ := call(t, fake, http.MethodDelete, recordPath(zone.ID, deleted.ID), fakesuperspace.APIKey, "")
	changed, _ := send(t, fake, http.MethodPatch, recordPath(zone.ID, kept.ID), map[string]any{"ttl": 600})

	assert.Equal(t, http.StatusAccepted, removed.StatusCode)
	assert.Equal(t, http.StatusAccepted, changed)
	actual := make([]string, 0, 2)
	for _, record := range readZoneRecords(t, fake, zone.ID) {
		actual = append(actual, idOf(t, record))
	}
	assert.Equal(t, []string{kept.ID, locked.ID}, actual)
}

func TestFake_ARedirectsRecordRefusesAChangeAndADelete(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := seedAddress(fake, zone.ID)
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
	nameless := map[string]any{"record_type": 0, "value": "192.0.2.1"}
	capitals := map[string]any{"record_type": 2, "name": "WWW", "value": "target.example.org"}
	elsewhere := map[string]any{"record_type": 2, "name": "other", "value": "target.example.org"}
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
		{
			name:     "a CNAME on another name than an A",
			first:    address,
			second:   elsewhere,
			expected: http.StatusOK,
		},
		{
			name:     "a CNAME in other capitals than an A",
			first:    address,
			second:   capitals,
			expected: http.StatusOK,
		},
		{
			name:     "a CNAME beside a record without a name",
			first:    nameless,
			second:   alias,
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

func TestFake_DoesNotCheckForAClashOnATypeNoClientCreates(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	create(t, fake, zone.ID, map[string]any{"record_type": models.TypeCNAME, "name": "www", "value": "target.example.org"})
	record := map[string]any{"record_type": models.TypePullZone, "name": "www", "value": "target"}

	status, answer := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)

	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, []any{"This record type cannot be created here. Contact support if you need it."}, answer["errors"])
}

func TestFake_NamesAClashAfterAWrongValue(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	create(t, fake, zone.ID, map[string]any{"name": "www", "value": "192.0.2.1"})
	record := map[string]any{"record_type": models.TypeCNAME, "name": "www", "value": "one"}

	status, answer := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)

	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Equal(t, []any{"one is not a valid hostname.\r", "The record with the same name already exists.\r"}, answer["errors"])
}

func TestFake_RefusesACreate(t *testing.T) {
	tests := []struct {
		name     string
		record   map[string]any
		expected []any
	}{
		{
			name:     "a TTL with a fraction",
			record:   map[string]any{"name": "www", "value": "192.0.2.1", "ttl": 300.5},
			expected: []any{"Ttl is not a number"},
		},
		{
			name:     "a TTL as text",
			record:   map[string]any{"name": "www", "value": "192.0.2.1", "ttl": "300"},
			expected: []any{"Ttl is not a number"},
		},
		{
			name:     "a TTL too large for a whole number",
			record:   map[string]any{"name": "www", "value": "192.0.2.1", "ttl": 1e19},
			expected: []any{"Ttl must be less than 604800"},
		},
		{
			name:     "an IPv6 address for an A",
			record:   map[string]any{"name": "www", "value": "2001:db8::1"},
			expected: []any{"Value is not a valid ip address"},
		},
		{
			name:     "an IPv6 address with a zone",
			record:   map[string]any{"record_type": models.TypeAAAA, "name": "www", "value": "2001:db8::1%eth0"},
			expected: []any{"Value is not a valid ipv6 address"},
		},
		{
			name:     "a TXT of two quotes",
			record:   map[string]any{"record_type": models.TypeTXT, "name": "www", "value": `""`},
			expected: []any{"Value can't be blank"},
		},
		{
			name:     "a long label that is not the first",
			record:   map[string]any{"name": "www." + strings.Repeat("a", 64), "value": "192.0.2.1"},
			expected: []any{"The domain name is not valid\r"},
		},
		{
			name:     "a type above the ones the API has",
			record:   map[string]any{"record_type": 17, "name": "www", "value": "text"},
			expected: []any{"Unknown record type\r"},
		},
		{
			name:     "a type below zero",
			record:   map[string]any{"record_type": -1, "name": "www", "value": "text"},
			expected: []any{"Unknown record type\r"},
		},
		{
			name:     "a CAA with a blank tag",
			record:   map[string]any{"record_type": models.TypeCAA, "name": "www", "value": "letsencrypt.org", "flags": 0, "record_tag": " "},
			expected: []any{"Record tag can't be blank"},
		},
		{
			name:     "a CAA without its flags and tag",
			record:   map[string]any{"record_type": models.TypeCAA, "name": "www", "value": "letsencrypt.org"},
			expected: []any{"Flags is not a number", "Record tag can't be blank"},
		},
		{
			name:   "an SRV with every fault",
			record: map[string]any{"record_type": models.TypeSRV, "name": "_sip._tcp", "value": "one", "ttl": 1, "weight": 101},
			expected: []any{
				"Ttl must be greater than 29",
				"one is not a valid hostname.\r",
				"Priority is not a number",
				"Weight must be less than 101",
				"Port is not a number",
			},
		},
		{
			name:     "a port below zero",
			record:   map[string]any{"record_type": models.TypeSRV, "name": "_sip._tcp", "value": "sip.example.org", "priority": 10, "weight": 5, "port": -1},
			expected: []any{"Port must be greater than or equal to 0"},
		},
		{
			name:     "a TLSA of matching type 2 with short data",
			record:   map[string]any{"record_type": models.TypeTLSA, "name": "_443._tcp", "value": "3 1 2 abab"},
			expected: []any{"Value certificate data must be 128 hex characters for matching type 2"},
		},
		{
			name:     "a TLSA of matching type 0 with data that is not hexadecimal",
			record:   map[string]any{"record_type": models.TypeTLSA, "name": "_443._tcp", "value": "3 1 0 xyz"},
			expected: []any{"Value certificate data must be hexadecimal"},
		},
		{
			name:     "a TLSA with five parts",
			record:   map[string]any{"record_type": models.TypeTLSA, "name": "_443._tcp", "value": "3 1 0 ab cd"},
			expected: []any{"Value must be usage selector matching-type certificate-data, e.g. 3 1 1 <hex>"},
		},
		{
			name:     "a TLSA with a usage that is no number",
			record:   map[string]any{"record_type": models.TypeTLSA, "name": "_443._tcp", "value": "x 1 0 ab"},
			expected: []any{"Value usage must be 0-3"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")

			status, answer := send(t, fake, http.MethodPost, recordsPath(zone.ID), test.record)

			assert.Equal(t, http.StatusUnprocessableEntity, status)
			assert.Equal(t, test.expected, answer["errors"])
			assert.Empty(t, readZoneRecords(t, fake, zone.ID))
		})
	}
}

func TestFake_ARefusedChangeLeavesTheRecordAsItWas(t *testing.T) {
	tests := []struct {
		name     string
		record   map[string]any
		change   map[string]any
		expected []any
	}{
		{
			name:     "a good field beside a wrong one",
			record:   map[string]any{"name": "www", "value": "192.0.2.1", "ttl": 300},
			change:   map[string]any{"ttl": 600, "value": "not-an-address"},
			expected: []any{"Value is not a valid ip address"},
		},
		{
			name:     "an MX priority set to null",
			record:   map[string]any{"record_type": models.TypeMX, "name": "www", "value": "mail.example.org", "priority": 10},
			change:   map[string]any{"priority": nil},
			expected: []any{"Priority is not a number"},
		},
		{
			name:     "a CAA tag set to null",
			record:   map[string]any{"record_type": models.TypeCAA, "name": "www", "value": "letsencrypt.org", "flags": 0, "record_tag": "issue"},
			change:   map[string]any{"record_tag": nil},
			expected: []any{"Record tag can't be blank"},
		},
		{
			name:     "a priority other than the number in front",
			record:   map[string]any{"record_type": models.TypeHTTPS, "name": "www", "value": `1 . alpn="h2"`},
			change:   map[string]any{"value": `3 . alpn="h2"`, "priority": 2},
			expected: []any{"Value priority in value (3) conflicts with priority (2)"},
		},
		{
			name:     "a weight below zero",
			record:   map[string]any{"record_type": models.TypeSRV, "name": "_sip._tcp", "value": "sip.example.org", "priority": 10, "weight": 5, "port": 5060},
			change:   map[string]any{"weight": -1},
			expected: []any{"Weight must be greater than or equal to 0"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			created := create(t, fake, zone.ID, test.record)

			status, answer := send(t, fake, http.MethodPatch, recordPath(zone.ID, idOf(t, created)), test.change)

			assert.Equal(t, http.StatusUnprocessableEntity, status)
			assert.Equal(t, test.expected, answer["errors"])
			assert.Equal(t, created, readRecord(t, fake, zone.ID, created))
		})
	}
}

func TestFake_AChangeChecksOnlyTheFieldsItSends(t *testing.T) {
	tests := []struct {
		name   string
		change map[string]any
	}{
		{
			name:   "a TTL, on a record without the priority its type needs",
			change: map[string]any{"ttl": 600},
		},
		{
			name:   "a priority, on a record whose value a create refuses",
			change: map[string]any{"priority": 5},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			record := fake.SeedRecord(zone.ID, models.Record{
				Type:  models.TypeMX,
				Name:  "www",
				Value: "one",
				TTL:   300,
			})

			status, _ := send(t, fake, http.MethodPatch, recordPath(zone.ID, record.ID), test.change)

			assert.Equal(t, http.StatusAccepted, status)
			assertHolds(t, test.change, read(t, fake, recordPath(zone.ID, record.ID))["dns_record"])
		})
	}
}

func TestFake_AChangeStoresNullForAFieldInAnotherForm(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	created := create(t, fake, zone.ID, map[string]any{"name": "www", "value": "192.0.2.1", "comment": "text", "record_tag": "tag", "weight": 10})
	change := map[string]any{"comment": 5, "record_tag": 5, "weight": "2"}

	status, _ := send(t, fake, http.MethodPatch, recordPath(zone.ID, idOf(t, created)), change)

	assert.Equal(t, http.StatusAccepted, status)
	assertHolds(t, map[string]any{"comment": "text", "record_tag": "tag", "weight": 10}, created)
	assertHolds(t, map[string]any{"comment": nil, "record_tag": nil, "weight": nil}, readRecord(t, fake, zone.ID, created))
}

func TestFake_HoldsAHugeNumberWithinWhatItKeepsExact(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := map[string]any{"name": "www", "value": "192.0.2.1", "priority": -1e300, "port": 1e300}

	actual := create(t, fake, zone.ID, record)

	assertHolds(t, map[string]any{"priority": -(1 << 53), "port": 1 << 53}, actual)
}

func TestFake_ACreatedRecordHoldsEveryField(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")

	actual := create(t, fake, zone.ID, map[string]any{"name": "www", "value": "192.0.2.1"})

	assert.Len(t, actual, 14)
	assertHolds(t, map[string]any{
		"record_type": 0,
		"name":        "www",
		"value":       "192.0.2.1",
		"ttl":         14400,
		"priority":    nil,
		"weight":      nil,
		"port":        nil,
		"flags":       nil,
		"record_tag":  nil,
		"comment":     nil,
		"site":        nil,
	}, actual)
	assert.NotEmpty(t, actual["id"])
	assert.NotEqual(t, "0001-01-01T00:00:00Z", actual["created_at"])
	assert.Equal(t, actual["created_at"], actual["updated_at"])
}

func TestFake_AChangeToNullEmptiesTheComment(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	created := create(t, fake, zone.ID, map[string]any{"name": "www", "value": "192.0.2.1", "comment": "text"})

	status, _ := send(t, fake, http.MethodPatch, recordPath(zone.ID, idOf(t, created)), map[string]any{"comment": nil})

	assert.Equal(t, http.StatusAccepted, status)
	assert.Equal(t, "text", created["comment"])
	assertHolds(t, map[string]any{"comment": nil}, readRecord(t, fake, zone.ID, created))
}

func TestFake_StripsOnePairOfQuotesFromAText(t *testing.T) {
	tests := []struct {
		name     string
		value    string
		expected string
	}{
		{
			name:     "a quote in front only",
			value:    `"front`,
			expected: `"front`,
		},
		{
			name:     "a quote at the end only",
			value:    `back"`,
			expected: `back"`,
		},
		{
			name:     "two pairs",
			value:    `""two""`,
			expected: `"two"`,
		},
		{
			name:     "white space inside the quotes",
			value:    `" in "`,
			expected: ` in `,
		},
		{
			name:     "one quote",
			value:    `"`,
			expected: `"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")

			actual := create(t, fake, zone.ID, map[string]any{"record_type": models.TypeTXT, "name": "www", "value": test.value})

			assert.Equal(t, test.expected, actual["value"])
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
	seededAt := time.Unix(0, 0).UTC()

	tests := []struct {
		name     string
		change   map[string]any
		status   int
		expected bool
	}{
		{
			name:     "the TTL it has",
			change:   map[string]any{"ttl": 300},
			status:   http.StatusAccepted,
			expected: false,
		},
		{
			name:     "no field",
			change:   map[string]any{},
			status:   http.StatusBadRequest,
			expected: false,
		},
		{
			name:     "a refused TTL",
			change:   map[string]any{"ttl": 1},
			status:   http.StatusUnprocessableEntity,
			expected: false,
		},
		{
			name:     "another TTL",
			change:   map[string]any{"ttl": 600},
			status:   http.StatusAccepted,
			expected: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			record := fake.SeedRecord(zone.ID, models.Record{
				Name:      "www",
				Value:     "192.0.2.1",
				TTL:       300,
				UpdatedAt: seededAt,
			})

			status, _ := send(t, fake, http.MethodPatch, recordPath(zone.ID, record.ID), test.change)

			actual := read(t, fake, recordPath(zone.ID, record.ID))["dns_record"]
			assert.Equal(t, test.status, status)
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
			expected: map[string]any{"value": `5 svc.example.org. alpn="h2"`, "priority": 5},
		},
		{
			name:     "a value with a number in front",
			change:   map[string]any{"value": `3 svc.example.org. alpn="h3"`},
			expected: map[string]any{"value": `3 svc.example.org. alpn="h3"`, "priority": 3},
		},
		{
			name:     "a value without one",
			change:   map[string]any{"value": `svc.example.org. alpn="h3"`},
			expected: map[string]any{"value": `1 svc.example.org. alpn="h3"`, "priority": 1},
		},
		{
			name:     "a value whose number is written otherwise, with the same priority",
			change:   map[string]any{"value": `03 svc.example.org. alpn="h3"`, "priority": 3},
			expected: map[string]any{"value": `03 svc.example.org. alpn="h3"`, "priority": 3},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			created := create(t, fake, zone.ID, map[string]any{"record_type": models.TypeSVCB, "name": "www", "value": `1 svc.example.org. alpn="h2"`})
			path := recordPath(zone.ID, idOf(t, created))

			status, _ := send(t, fake, http.MethodPatch, path, test.change)

			require.Equal(t, http.StatusAccepted, status)
			assertHolds(t, test.expected, read(t, fake, path)["dns_record"])
		})
	}
}

func TestFake_AServiceValueWithoutANumberOrAPriorityStays(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")

	actual := create(t, fake, zone.ID, map[string]any{"record_type": models.TypeHTTPS, "name": "www", "value": `. alpn="h2"`})

	assertHolds(t, map[string]any{"value": `. alpn="h2"`, "priority": nil}, actual)
}

func TestFake_AServiceValueWithItsPriorityInFrontIsStoredAsSent(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")

	actual := create(t, fake, zone.ID, map[string]any{"record_type": models.TypeHTTPS, "name": "www", "value": "01 .", "priority": 1})

	assertHolds(t, map[string]any{"value": "01 .", "priority": 1}, actual)
}

func TestFake_APriorityChangedToNullKeepsTheNumberInFront(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	created := create(t, fake, zone.ID, map[string]any{"record_type": models.TypeHTTPS, "name": "www", "value": `1 . alpn="h2"`})

	status, _ := send(t, fake, http.MethodPatch, recordPath(zone.ID, idOf(t, created)), map[string]any{"priority": nil})

	assert.Equal(t, http.StatusAccepted, status)
	assertHolds(t, map[string]any{"value": `1 . alpn="h2"`, "priority": 1}, readRecord(t, fake, zone.ID, created))
}

func TestFake_TakesTLSADataOfTheLengthItsMatchingTypeAsks(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{
			name:  "matching type 0, any length",
			value: "3 1 0 abc",
		},
		{
			name:  "matching type 2, 128 characters",
			value: fmt.Sprintf("3 1 2 %s", strings.Repeat("ab", 64)),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")

			actual := create(t, fake, zone.ID, map[string]any{"record_type": models.TypeTLSA, "name": "_443._tcp", "value": test.value})

			assert.Equal(t, test.value, actual["value"])
		})
	}
}

func TestFake_LooksAtAFlattensClashBeforeItsType(t *testing.T) {
	tests := []struct {
		name     string
		on       string
		expected []any
	}{
		{
			name:     "on the name of an A record",
			on:       "www",
			expected: []any{"The record with the same name already exists.\r"},
		},
		{
			name:     "on a free name",
			on:       "free",
			expected: []any{"Unknown record type\r"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			seedAddress(fake, zone.ID)
			record := map[string]any{"record_type": models.TypeFlatten, "name": test.on, "value": "target.example.org"}

			status, answer := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)

			assert.Equal(t, http.StatusUnprocessableEntity, status)
			assert.Equal(t, test.expected, answer["errors"])
		})
	}
}

func TestFake_AChangeWithoutAFieldIsA400(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	created := create(t, fake, zone.ID, map[string]any{"name": "www", "value": "192.0.2.1"})

	response, answer := call(t, fake, http.MethodPatch, recordPath(zone.ID, idOf(t, created)), fakesuperspace.APIKey, `{"dns_record": {}}`)

	assert.Equal(t, http.StatusBadRequest, response.StatusCode)
	assert.JSONEq(t, `{"status": 400, "error": "Bad Request"}`, answer)
	assert.Equal(t, created, readRecord(t, fake, zone.ID, created))
}

// asGiven returns seeded without what SeedRecord fills in for given: an ID and the times.
// It takes the site as given too: the test compares the site's JSON apart.
func asGiven(given, seeded models.Record) models.Record {
	seeded.Site = given.Site
	if given.ID == "" {
		seeded.ID = ""
	}
	if given.CreatedAt.IsZero() {
		seeded.CreatedAt = time.Time{}
	}
	if given.UpdatedAt.IsZero() {
		seeded.UpdatedAt = time.Time{}
	}

	return seeded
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
		{
			name: "a record with every field a type can have",
			record: models.Record{
				Type:     models.TypeSRV,
				Name:     "_sip._tcp",
				Value:    "sip.example.org",
				TTL:      300,
				Priority: new(10),
				Weight:   new(20),
				Port:     new(5060),
				Flags:    new(1),
				Tag:      new("issue"),
				Comment:  "text",
				Site:     json.RawMessage(`{"id":"0d000000-0000-4000-8000-000000000002"}`),
			},
		},
		{
			name: "a record with an ID and its times",
			record: models.Record{
				ID:        "0e000000-0000-4000-8000-000000000001",
				Type:      models.TypeTXT,
				Name:      "WWW.example.com.",
				Value:     `"quoted"`,
				TTL:       5,
				CreatedAt: time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC),
				UpdatedAt: time.Date(2002, 3, 4, 5, 6, 7, 0, time.UTC),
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
			assert.Equal(t, test.record, asGiven(test.record, seeded))
			assert.Equal(t, test.record.HasSite(), seeded.HasSite())
			if test.record.HasSite() {
				assert.JSONEq(t, string(test.record.Site), string(seeded.Site))
			}
			assert.NotEmpty(t, seeded.ID)
			assert.False(t, seeded.CreatedAt.IsZero())
			assert.False(t, seeded.UpdatedAt.IsZero())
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

func TestFake_A202HasAContentType(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := seedAddress(fake, zone.ID)
	address := recordPath(zone.ID, record.ID)

	changed, changeBody := call(t, fake, http.MethodPatch, address, fakesuperspace.APIKey, `{"dns_record":{"ttl":600}}`)
	deleted, deleteBody := call(t, fake, http.MethodDelete, address, fakesuperspace.APIKey, "")

	assert.Equal(t, "application/json", changed.Header.Get("Content-Type"))
	assert.Equal(t, "application/json", deleted.Header.Get("Content-Type"))
	assert.Empty(t, changeBody)
	assert.Empty(t, deleteBody)
}

func TestFake_ASeededRecordWithoutACommentHasANullOne(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := seedAddress(fake, zone.ID)

	actual, ok := read(t, fake, recordPath(zone.ID, record.ID))["dns_record"].(map[string]any)

	require.True(t, ok)
	require.Contains(t, actual, "comment")
	assert.Nil(t, actual["comment"])
}

func TestFake_Endpoint(t *testing.T) {
	fake := fakesuperspace.New(t)

	actual := fake.Endpoint()

	assert.Equal(t, fake.URL+"/api", actual)
}
