package fakesuperspace_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// listZones returns the zones of one page of the list.
func listZones(t *testing.T, fake *fakesuperspace.Server, query string) []any {
	t.Helper()

	zones, ok := read(t, fake, "/api/dns_zones"+query)["dns_zones"].([]any)
	require.True(t, ok)

	return zones
}

func TestFake_ListsZonesInPagesOfAHundred(t *testing.T) {
	fake := fakesuperspace.New(t)
	for i := range 250 {
		fake.SeedZone(fmt.Sprintf("zone-%03d.example.com", i))
	}

	tests := []struct {
		name     string
		query    string
		expected int
	}{
		{
			name:     "the first page",
			query:    "?per_page=100&page=1",
			expected: 100,
		},
		{
			name:     "the second page",
			query:    "?per_page=100&page=2",
			expected: 100,
		},
		{
			name:     "the last page",
			query:    "?per_page=100&page=3",
			expected: 50,
		},
		{
			name:     "past the end",
			query:    "?per_page=100&page=4",
			expected: 0,
		},
		{
			name:     "far past the end",
			query:    "?per_page=100&page=9223372036854775807",
			expected: 0,
		},
		{
			name:     "more than a page holds",
			query:    "?per_page=500",
			expected: 100,
		},
		{
			name:     "a small page",
			query:    "?per_page=2",
			expected: 2,
		},
		{
			name:     "no page size",
			query:    "",
			expected: 50,
		},
		{
			name:     "a page size that is no number",
			query:    "?per_page=x",
			expected: 50,
		},
		{
			name:     "page zero",
			query:    "?page=0",
			expected: 50,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := listZones(t, fake, test.query)

			assert.Len(t, actual, test.expected)
		})
	}

	seen := map[string]bool{}

	for page := 1; page <= 3; page++ {
		for _, zone := range listZones(t, fake, fmt.Sprintf("?per_page=100&page=%d", page)) {
			seen[idOf(t, zone)] = true
		}
	}

	assert.Len(t, seen, 250)
}

func TestFake_OrdersZonesWithoutTheirHyphensAndDots(t *testing.T) {
	fake := fakesuperspace.New(t)
	for _, name := range []string{"a.d.example.com", "ab.example.com", "a-c.example.com", "a-b.example.com"} {
		fake.SeedZone(name)
	}

	zones := listZones(t, fake, "")

	actual := make([]any, 0, len(zones))
	for _, zone := range zones {
		fields, ok := zone.(map[string]any)
		require.True(t, ok)
		actual = append(actual, fields["name"])
	}
	assert.Equal(t, []any{"a-b.example.com", "ab.example.com", "a-c.example.com", "a.d.example.com"}, actual)
}

func TestFake_AListedZoneHasNoRecordsOrNameservers(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	seedAddress(fake, zone.ID)
	before := read(t, fake, zonePath(zone.ID))

	zones := listZones(t, fake, "")

	require.Len(t, zones, 1)
	assert.NotContains(t, zones[0], "records")
	assert.NotContains(t, zones[0], "nameservers")
	assertHolds(t, map[string]any{"id": zone.ID, "name": "example.com"}, zones[0])
	assert.Equal(t, before, read(t, fake, zonePath(zone.ID)))
}

func TestFake_SeedZoneReturnsTheZoneItAdded(t *testing.T) {
	fake := fakesuperspace.New(t)

	actual := fake.SeedZone("example.com")

	assert.Equal(t, "example.com", actual.Name)
	assert.Equal(t, []string{"ns1.example.net", "ns2.example.net"}, actual.Nameservers)
	assert.Equal(t, "Example", actual.Account.Name)
	assert.Empty(t, actual.Records)
	assert.False(t, actual.CreatedAt.IsZero())
	assert.False(t, actual.UpdatedAt.IsZero())
}

func TestFake_AZoneReadHoldsItsRecordsAndNameservers(t *testing.T) {
	fake := fakesuperspace.New(t)
	seeded := fake.SeedZone("example.com")
	empty := readZoneRecords(t, fake, seeded.ID)

	create(t, fake, seeded.ID, map[string]any{"name": "www", "value": "192.0.2.1"})

	actual := read(t, fake, zonePath(seeded.ID))["dns_zone"]
	assert.Empty(t, empty)
	assert.Len(t, readZoneRecords(t, fake, seeded.ID), 1)
	assertHolds(t, map[string]any{
		"id":          seeded.ID,
		"name":        "example.com",
		"nameservers": []string{"ns1.example.net", "ns2.example.net"},
		"account": models.Account{
			ID:   "0a000000-0000-4000-8000-000000000001",
			Name: "Example",
		},
	}, actual)
}

func TestFake_ACreateLeavesTheZonesUpdatedAtAlone(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	before := read(t, fake, zonePath(zone.ID))["dns_zone"]

	create(t, fake, zone.ID, map[string]any{"name": "www", "value": "192.0.2.1"})

	actual := read(t, fake, zonePath(zone.ID))["dns_zone"]
	assert.Equal(t, before.(map[string]any)["updated_at"], actual.(map[string]any)["updated_at"])
}

func TestFake_GivesIDsOfAMadeUpForm(t *testing.T) {
	fake := fakesuperspace.New(t)

	zone := fake.SeedZone("example.com")
	record := seedAddress(fake, zone.ID)

	assert.Regexp(t, `^0b000000-0000-4000-8000-[0-9a-f]{12}$`, zone.ID)
	assert.Regexp(t, `^0c000000-0000-4000-8000-[0-9a-f]{12}$`, record.ID)
	assert.NotEqual(t, record.ID, seedAddress(fake, zone.ID).ID)
}

// The two switches of a zone's DNSSEC as the client sends them.
const (
	switchOn  = `{"dns_zone":{"dnssec":true}}`
	switchOff = `{"dns_zone":{"dnssec":false}}`
)

// postZone sends body as a zone create with the fake's key, for account unless that is empty.
func postZone(t *testing.T, fake *fakesuperspace.Server, account, body string) (*http.Response, string) {
	t.Helper()

	header := http.Header{"Authorization": {fmt.Sprintf("Bearer %s", fakesuperspace.APIKey)}}
	if account != "" {
		header.Set("X-Auth-Account", account)
	}

	return callWith(t, fake, http.MethodPost, "/api/dns_zones", header, body)
}

// createZone creates a zone called name in the fake's account, requires a 200 and returns the zone as answered.
func createZone(t *testing.T, fake *fakesuperspace.Server, name string) map[string]any {
	t.Helper()

	response, answer := postZone(t, fake, fakesuperspace.AccountID, fmt.Sprintf(`{"dns_zone":{"name":%q}}`, name))
	require.Equal(t, http.StatusOK, response.StatusCode, answer)

	return zoneOf(t, answer)
}

// switchDNSSEC sends body as a change of the zone, requires a 200 and returns the zone as answered.
func switchDNSSEC(t *testing.T, fake *fakesuperspace.Server, zoneID, body string) map[string]any {
	t.Helper()

	response, answer := call(t, fake, http.MethodPatch, zonePath(zoneID), fakesuperspace.APIKey, body)
	require.Equal(t, http.StatusOK, response.StatusCode, answer)

	return zoneOf(t, answer)
}

// deleteZone deletes the zone and requires the API's empty 202.
func deleteZone(t *testing.T, fake *fakesuperspace.Server, zoneID string) {
	t.Helper()

	response, answer := call(t, fake, http.MethodDelete, zonePath(zoneID), fakesuperspace.APIKey, "")
	require.Equal(t, http.StatusAccepted, response.StatusCode)
	require.Equal(t, "application/json", response.Header.Get("Content-Type"))
	require.Empty(t, answer)
}

// readZone returns the zone as a read answers it.
func readZone(t *testing.T, fake *fakesuperspace.Server, zoneID string) map[string]any {
	t.Helper()

	zone, ok := read(t, fake, zonePath(zoneID))["dns_zone"].(map[string]any)
	require.True(t, ok)

	return zone
}

// zoneOf requires a zone in answer and returns it.
func zoneOf(t *testing.T, answer string) map[string]any {
	t.Helper()

	zone, ok := decode(t, answer)["dns_zone"].(map[string]any)
	require.True(t, ok, answer)

	return zone
}

// zoneNames returns the name of every zone, in the list's order.
func zoneNames(t *testing.T, fake *fakesuperspace.Server) []string {
	t.Helper()

	zones := listZones(t, fake, "?per_page=100")
	names := make([]string, 0, len(zones))
	for _, zone := range zones {
		names = append(names, stringOr(zone.(map[string]any)["name"], ""))
	}

	return names
}

func TestFake_AZoneCreateLooksAtTheAccountFirst(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "a name the fake makes a zone for",
			body: `{"dns_zone":{"name":"example.org"}}`,
		},
		{
			name: "an empty body",
			body: `{}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)

			without, withoutAnswer := postZone(t, fake, "", tt.body)
			unknown, unknownAnswer := postZone(t, fake, "0a000000-0000-4000-8000-000000000002", tt.body)

			assert.Equal(t, http.StatusBadRequest, without.StatusCode)
			assert.JSONEq(t, `{"errors":["Missing X-Auth-Account"]}`, withoutAnswer)
			assert.Equal(t, http.StatusUnauthorized, unknown.StatusCode)
			assert.Equal(t, "HTTP Token: Access denied.", unknownAnswer)
			assert.Equal(t, `Token realm="Application"`, unknown.Header.Get("WWW-Authenticate"))
			assert.Empty(t, zoneNames(t, fake))
		})
	}
}

func TestFake_RefusesAZoneCreate(t *testing.T) {
	const (
		notTopLevel = "Name is not a top level domain name"
		invalid     = "Name is an invalid domain name"
	)

	tests := []struct {
		name           string
		body           string
		expectedStatus int
		expectedBody   string
	}{
		{
			name:           "an empty body",
			body:           `{}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
		},
		{
			name:           "an empty wrapper",
			body:           `{"dns_zone":{}}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
		},
		{
			name:           "a wrapper that is no object",
			body:           `{"dns_zone":5}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
		},
		{
			name:           "a member the fake does not read, without the wrapper",
			body:           `{"bogus":1}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
		},
		{
			name:           "a body that is no JSON",
			body:           `name=example.org`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
		},
		{
			name:           "an empty name",
			body:           `{"dns_zone":{"name":""}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal("Name is missing"),
		},
		{
			name:           "a dnssec without a name",
			body:           `{"dns_zone":{"dnssec":true}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal("Name is missing"),
		},
		{
			name:           "a name that is no text",
			body:           `{"dns_zone":{"name":5}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal("Name is missing"),
		},
		{
			name:           "a name below a zone",
			body:           `{"dns_zone":{"name":"www.example.org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "a name below a zone, without the wrapper",
			body:           `{"name":"www.example.org"}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "a dot at the end",
			body:           `{"dns_zone":{"name":"example.org."}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "one label with a dot at its end",
			body:           `{"dns_zone":{"name":"org."}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "one label",
			body:           `{"dns_zone":{"name":"org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "a space in a name below a zone",
			body:           `{"dns_zone":{"name":"a b.example.org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "the extension example",
			body:           `{"dns_zone":{"name":"zone.example"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "the extension test",
			body:           `{"dns_zone":{"name":"zone.TEST"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "the extension invalid",
			body:           `{"dns_zone":{"name":"zone.invalid"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "the extension localhost",
			body:           `{"dns_zone":{"name":"zone.localhost"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "an underscore in a label",
			body:           `{"dns_zone":{"name":"a_b.org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "an underscore in the extension",
			body:           `{"dns_zone":{"name":"example.o_g"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "a letter outside a to z",
			body:           `{"dns_zone":{"name":"é.org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "a label of 64 letters",
			body:           fmt.Sprintf(`{"dns_zone":{"name":"%s.org"}}`, strings.Repeat("a", 64)),
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "an empty label",
			body:           `{"dns_zone":{"name":".org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "a name a zone has, in other capitals",
			body:           `{"dns_zone":{"name":"EXAMPLE.COM"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal("Name is already in use"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			fake.SeedZone("example.net")
			fake.SeedZone("example.com")

			response, answer := postZone(t, fake, fakesuperspace.AccountID, tt.body)

			assert.Equal(t, tt.expectedStatus, response.StatusCode)
			assert.JSONEq(t, tt.expectedBody, answer)
			assert.Equal(t, []string{"example.com", "example.net"}, zoneNames(t, fake))
		})
	}
}

// refusal is the body of a zone create refused with text.
func refusal(text string) string {
	return fmt.Sprintf(`{"errors":[%q],"code":"invalid_zone"}`, text)
}

func TestFake_CreatesAZone(t *testing.T) {
	longest := fmt.Sprintf("%s.org", strings.Repeat("a", 63))

	tests := []struct {
		name     string
		body     string
		expected string
	}{
		{
			name:     "a name in capitals",
			body:     `{"dns_zone":{"name":"EXAMPLE.ORG"}}`,
			expected: "example.org",
		},
		{
			name:     "a name without the wrapper",
			body:     `{"name":"example.org"}`,
			expected: "example.org",
		},
		{
			name:     "a dnssec next to the name, which is not read",
			body:     `{"dns_zone":{"name":"example.org","dnssec":true}}`,
			expected: "example.org",
		},
		{
			name:     "the first and last letters and digits, and a hyphen",
			body:     `{"dns_zone":{"name":"AZ-az09.org"}}`,
			expected: "az-az09.org",
		},
		{
			name:     "a label of 63 letters",
			body:     fmt.Sprintf(`{"dns_zone":{"name":%q}}`, longest),
			expected: longest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			seeded := fake.SeedZone("example.com")

			response, answer := postZone(t, fake, fakesuperspace.AccountID, tt.body)

			require.Equal(t, http.StatusOK, response.StatusCode, answer)
			actual := zoneOf(t, answer)
			assertHolds(t, map[string]any{
				"name":        tt.expected,
				"dnssec":      false,
				"dnssec_data": nil,
				"nameservers": []string{"ns1.example.net", "ns2.example.net"},
				"records":     []any{},
				"account": models.Account{
					ID:   fakesuperspace.AccountID,
					Name: "Example",
				},
			}, actual)
			assert.Regexp(t, `^0b000000-0000-4000-8000-[0-9a-f]{12}$`, actual["id"])
			assert.NotEqual(t, seeded.ID, actual["id"])
			assert.Equal(t, actual["created_at"], actual["updated_at"])
			assert.ElementsMatch(t, []string{"example.com", tt.expected}, zoneNames(t, fake))
			assert.Equal(t, actual, readZone(t, fake, idOf(t, actual)))
		})
	}
}

func TestFake_SigningGivesAZoneAKey(t *testing.T) {
	fake := fakesuperspace.New(t)
	zoneID := idOf(t, createZone(t, fake, "example.org"))

	signed := switchDNSSEC(t, fake, zoneID, switchOn)

	key, ok := signed["dnssec_data"].(map[string]any)
	require.True(t, ok, signed)
	assert.Equal(t, true, signed["dnssec"])
	assert.Len(t, key, 9)
	assertHolds(t, map[string]any{
		"Enabled":      true,
		"DigestType":   "SHA256 (2)",
		"Algorithm":    13,
		"Flags":        257,
		"DsConfigured": false,
	}, key)
	assert.Regexp(t, `^[0-9A-F]{64}$`, key["Digest"])
	assert.Regexp(t, `^[A-Za-z0-9+/]{86}==$`, key["PublicKey"])
	assert.Equal(t, fmt.Sprintf("example.org. 3600 IN DS %v 13 2 %v", key["KeyTag"], key["Digest"]), key["DsRecord"])
}

func TestFake_UnsigningTakesTheKeyAway(t *testing.T) {
	fake := fakesuperspace.New(t)
	zoneID := idOf(t, createZone(t, fake, "example.org"))
	switchDNSSEC(t, fake, zoneID, switchOn)

	unsigned := switchDNSSEC(t, fake, zoneID, switchOff)

	assert.Equal(t, false, unsigned["dnssec"])
	assert.Nil(t, unsigned["dnssec_data"])
}

func TestFake_ASwitchKeepsTheRecords(t *testing.T) {
	fake := fakesuperspace.New(t)
	zoneID := idOf(t, createZone(t, fake, "example.org"))
	create(t, fake, zoneID, map[string]any{"name": "www", "value": "192.0.2.1"})
	records := readZone(t, fake, zoneID)["records"]

	signed := switchDNSSEC(t, fake, zoneID, switchOn)
	unsigned := switchDNSSEC(t, fake, zoneID, switchOff)

	assert.Len(t, records, 1)
	assert.Equal(t, records, signed["records"])
	assert.Equal(t, records, unsigned["records"])
}

func TestFake_ASwitchMovesUpdatedAt(t *testing.T) {
	fake := fakesuperspace.New(t)
	made := createZone(t, fake, "example.org")

	signed := switchDNSSEC(t, fake, idOf(t, made), switchOn)
	unsigned := switchDNSSEC(t, fake, idOf(t, made), switchOff)

	assert.NotEqual(t, made["updated_at"], signed["updated_at"])
	assert.NotEqual(t, signed["updated_at"], unsigned["updated_at"])
}

func TestFake_TheListShowsWhetherAZoneIsSigned(t *testing.T) {
	fake := fakesuperspace.New(t)
	zoneID := idOf(t, createZone(t, fake, "example.org"))

	signed := switchDNSSEC(t, fake, zoneID, switchOn)
	listedSigned, _ := listZones(t, fake, "")[0].(map[string]any)
	switchDNSSEC(t, fake, zoneID, switchOff)
	listedUnsigned, _ := listZones(t, fake, "")[0].(map[string]any)

	assert.Equal(t, true, listedSigned["dnssec"])
	assert.Equal(t, signed["dnssec_data"], listedSigned["dnssec_data"])
	assert.Equal(t, false, listedUnsigned["dnssec"])
	assert.Nil(t, listedUnsigned["dnssec_data"])
}

func TestFake_ASwitchToWhatAZoneIsChangesNothing(t *testing.T) {
	tests := []struct {
		name string
		// first brings the zone to its state; a new zone is not signed.
		first string
		again string
	}{
		{
			name:  "a second on",
			first: switchOn,
			again: switchOn,
		},
		{
			name:  "a second on without the wrapper",
			first: switchOn,
			again: `{"dnssec":true}`,
		},
		{
			name:  "an off for a zone that is not signed",
			again: switchOff,
		},
		{
			name:  "an off without the wrapper for a zone that is not signed",
			again: `{"dnssec":false}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zoneID := idOf(t, createZone(t, fake, "example.org"))
			if tt.first != "" {
				switchDNSSEC(t, fake, zoneID, tt.first)
			}
			before := readZone(t, fake, zoneID)

			answered := switchDNSSEC(t, fake, zoneID, tt.again)

			// The whole zone, so its key and its updated_at too.
			assert.Equal(t, before, answered)
			assert.Equal(t, before, readZone(t, fake, zoneID))
		})
	}
}

func TestFake_EachSigningGivesANewKey(t *testing.T) {
	fake := fakesuperspace.New(t)
	zoneID := idOf(t, createZone(t, fake, "example.org"))
	otherID := idOf(t, createZone(t, fake, "example.net"))

	first := switchDNSSEC(t, fake, zoneID, switchOn)
	other := switchDNSSEC(t, fake, otherID, switchOn)
	switchDNSSEC(t, fake, zoneID, switchOff)
	again := switchDNSSEC(t, fake, zoneID, switchOn)
	deleteZone(t, fake, zoneID)
	remade := switchDNSSEC(t, fake, idOf(t, createZone(t, fake, "example.org")), switchOn)

	for _, member := range []string{"KeyTag", "Digest", "PublicKey", "DsRecord"} {
		values := map[any]bool{}
		for _, signed := range []map[string]any{first, other, again, remade} {
			key, ok := signed["dnssec_data"].(map[string]any)
			require.True(t, ok, signed)
			values[key[member]] = true
		}
		assert.Len(t, values, 4, member)
	}
}

func TestFake_ASwitchReadsItsBody(t *testing.T) {
	tests := []struct {
		name           string
		body           string
		expectedStatus int
		// expectedBody is the body of a refusal; a 200 answers with the zone.
		expectedBody   string
		expectedSigned bool
	}{
		{
			name:           "an empty body",
			body:           `{}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
			expectedSigned: true,
		},
		{
			name:           "an empty wrapper",
			body:           `{"dns_zone":{}}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
			expectedSigned: true,
		},
		{
			name:           "null",
			body:           `{"dns_zone":{"dnssec":null}}`,
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   `{"status":500,"error":"Internal Server Error"}`,
			expectedSigned: true,
		},
		{
			name:           "a member the API does not know",
			body:           `{"dns_zone":{"bogus":1}}`,
			expectedStatus: http.StatusOK,
			expectedSigned: true,
		},
		{
			name:           "a name, which a change cannot set",
			body:           `{"dns_zone":{"name":"example.net"}}`,
			expectedStatus: http.StatusOK,
			expectedSigned: true,
		},
		{
			name:           "false as a text, which the fake does not read",
			body:           `{"dns_zone":{"dnssec":"false"}}`,
			expectedStatus: http.StatusOK,
			expectedSigned: true,
		},
		{
			name:           "a switch without the wrapper",
			body:           `{"dnssec":false}`,
			expectedStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zoneID := idOf(t, createZone(t, fake, "example.org"))
			before := switchDNSSEC(t, fake, zoneID, switchOn)

			response, answer := call(t, fake, http.MethodPatch, zonePath(zoneID), fakesuperspace.APIKey, tt.body)

			after := readZone(t, fake, zoneID)
			assert.Equal(t, tt.expectedStatus, response.StatusCode)
			if tt.expectedBody != "" {
				assert.JSONEq(t, tt.expectedBody, answer)
			} else {
				assert.Equal(t, after, zoneOf(t, answer))
			}
			assert.Equal(t, tt.expectedSigned, after["dnssec"])
			if tt.expectedSigned {
				// Nothing changed: the name, the key and updated_at are as they were.
				assert.Equal(t, before, after)
			}
		})
	}

	t.Run("null for a zone that is not signed", func(t *testing.T) {
		fake := fakesuperspace.New(t)
		made := createZone(t, fake, "example.org")

		response, _ := call(t, fake, http.MethodPatch, zonePath(idOf(t, made)), fakesuperspace.APIKey, `{"dns_zone":{"dnssec":null}}`)

		assert.Equal(t, http.StatusInternalServerError, response.StatusCode)
		assert.Equal(t, made, readZone(t, fake, idOf(t, made)))
	})

	t.Run("an ID no zone has, whatever the body", func(t *testing.T) {
		fake := fakesuperspace.New(t)

		response, answer := call(t, fake, http.MethodPatch, zonePath("0b000000-0000-4000-8000-00000000ffff"), fakesuperspace.APIKey, `{}`)

		assert.Equal(t, http.StatusNotFound, response.StatusCode)
		assert.Empty(t, answer)
	})
}

func TestFake_ADeleteTakesTheZoneAndItsRecords(t *testing.T) {
	tests := []struct {
		name   string
		signed bool
	}{
		{
			name: "a zone that is not signed",
		},
		{
			name:   "a signed zone",
			signed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			fake.SeedZone("example.com")
			zoneID := idOf(t, createZone(t, fake, "example.org"))
			recordID := idOf(t, create(t, fake, zoneID, map[string]any{"name": "www", "value": "192.0.2.1"}))
			if tt.signed {
				switchDNSSEC(t, fake, zoneID, switchOn)
			}

			deleteZone(t, fake, zoneID)

			assert.Equal(t, []string{"example.com"}, zoneNames(t, fake))
			for _, gone := range []string{zonePath(zoneID), recordsPath(zoneID), recordPath(zoneID, recordID)} {
				after, _ := call(t, fake, http.MethodGet, gone, fakesuperspace.APIKey, "")
				assert.Equal(t, http.StatusNotFound, after.StatusCode, gone)
			}

			again, againAnswer := call(t, fake, http.MethodDelete, zonePath(zoneID), fakesuperspace.APIKey, "")
			remade := createZone(t, fake, "example.org")

			assert.Equal(t, http.StatusNotFound, again.StatusCode)
			assert.Empty(t, againAnswer)
			assert.NotEqual(t, zoneID, remade["id"])
			assert.Empty(t, remade["records"])
			assert.Equal(t, false, remade["dnssec"])
		})
	}
}

func TestFake_ADeleteLeavesAnotherZoneOfTheNameAlone(t *testing.T) {
	// SeedZone makes a second zone of one name, which a create does not.
	fake := fakesuperspace.New(t)
	first, second := fake.SeedZone("example.com"), fake.SeedZone("example.com")

	deleteZone(t, fake, first.ID)

	assert.Equal(t, second.ID, readZone(t, fake, second.ID)["id"])
	assert.Equal(t, []string{"example.com"}, zoneNames(t, fake))
}

func TestFake_AZoneOfASiteOrARedirectRefusesItsDelete(t *testing.T) {
	const (
		linkedSites = `{"errors":["Unable to delete, has linked sites."]}`
		redirects   = `{"errors":["Unable to delete, has redirects."]}`
	)

	tests := []struct {
		name     string
		site     bool
		redirect bool
		expected string
	}{
		{
			name:     "a zone with a site's record",
			site:     true,
			expected: linkedSites,
		},
		{
			name:     "a zone with a redirect's record",
			redirect: true,
			expected: redirects,
		},
		{
			name:     "a zone with both, which the site decides",
			site:     true,
			redirect: true,
			expected: linkedSites,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zone := fake.SeedZone("example.com")
			// The redirect's record first, so that the order of the records does not decide.
			if tt.redirect {
				fake.LockForRedirect(zone.ID, seedAddress(fake, zone.ID).ID)
			}
			if tt.site {
				fake.SeedRecord(zone.ID, models.Record{
					Name:  "www",
					Value: "192.0.2.1",
					Site:  json.RawMessage(`{"id":"0d000000-0000-4000-8000-000000000001"}`),
				})
			}

			response, answer := call(t, fake, http.MethodDelete, zonePath(zone.ID), fakesuperspace.APIKey, "")

			assert.Equal(t, http.StatusUnprocessableEntity, response.StatusCode)
			assert.JSONEq(t, tt.expected, answer)
			assert.Equal(t, []string{"example.com"}, zoneNames(t, fake))
		})
	}
}
