package fakesuperspace_test

import (
	"encoding/json"
	"fmt"
	"io"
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

// zoneCall sends one request with the fake's key and, unless account is empty, for that account.
func zoneCall(t *testing.T, fake *fakesuperspace.Server, method, path, account, body string) (*http.Response, string) {
	t.Helper()

	request, err := http.NewRequestWithContext(t.Context(), method, fake.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	request.Header.Set("Authorization", fmt.Sprintf("Bearer %s", fakesuperspace.APIKey))
	if account != "" {
		request.Header.Set("X-Auth-Account", account)
	}

	response, err := fake.Client().Do(request)
	require.NoError(t, err)
	defer func() { assert.NoError(t, response.Body.Close()) }()

	answer, err := io.ReadAll(response.Body)
	require.NoError(t, err)

	return response, string(answer)
}

// createZone creates a zone called name in the fake's account, requires a 200 and returns the zone as answered.
func createZone(t *testing.T, fake *fakesuperspace.Server, name string) map[string]any {
	t.Helper()

	response, answer := zoneCall(t, fake, http.MethodPost, "/api/dns_zones", fakesuperspace.AccountID, fmt.Sprintf(`{"dns_zone":{"name":%q}}`, name))
	require.Equal(t, http.StatusOK, response.StatusCode, answer)

	return zoneOf(t, answer)
}

// switchDNSSEC sends body as a change of the zone, requires a 200 and returns the zone as answered.
func switchDNSSEC(t *testing.T, fake *fakesuperspace.Server, zoneID, body string) map[string]any {
	t.Helper()

	response, answer := zoneCall(t, fake, http.MethodPatch, zonePath(zoneID), "", body)
	require.Equal(t, http.StatusOK, response.StatusCode, answer)

	return zoneOf(t, answer)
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

func TestFake_RefusesAZoneCreate(t *testing.T) {
	const (
		notTopLevel = "Name is not a top level domain name"
		invalid     = "Name is an invalid domain name"
	)

	tests := []struct {
		name           string
		account        string
		body           string
		expectedStatus int
		expectedBody   string
	}{
		{
			name:           "no account",
			body:           `{"dns_zone":{"name":"example.org"}}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"errors":["Missing X-Auth-Account"]}`,
		},
		{
			name:           "an account the fake does not know",
			account:        "0a000000-0000-4000-8000-000000000002",
			body:           `{"dns_zone":{"name":"example.org"}}`,
			expectedStatus: http.StatusUnauthorized,
		},
		{
			name:           "an empty body",
			account:        fakesuperspace.AccountID,
			body:           `{}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
		},
		{
			name:           "an empty wrapper",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{}}`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
		},
		{
			name:           "a body that is no JSON",
			account:        fakesuperspace.AccountID,
			body:           `name=example.org`,
			expectedStatus: http.StatusBadRequest,
			expectedBody:   `{"status":400,"error":"Bad Request"}`,
		},
		{
			name:           "an empty name",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":""}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal("Name is missing"),
		},
		{
			name:           "a name below a zone",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"www.example.org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "a name below a zone, without the wrapper",
			account:        fakesuperspace.AccountID,
			body:           `{"name":"www.example.org"}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "a dot at the end",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"example.org."}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "one label",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "a space in a name below a zone",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"a b.example.org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(notTopLevel),
		},
		{
			name:           "the extension example",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"zone.example"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "the extension test",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"zone.TEST"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "the extension invalid",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"zone.invalid"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "the extension localhost",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"zone.localhost"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "an underscore in a label",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"a_b.org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "a label of 64 letters",
			account:        fakesuperspace.AccountID,
			body:           fmt.Sprintf(`{"dns_zone":{"name":"%s.org"}}`, strings.Repeat("a", 64)),
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "an empty label",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":".org"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal(invalid),
		},
		{
			name:           "a name a zone has, in other capitals",
			account:        fakesuperspace.AccountID,
			body:           `{"dns_zone":{"name":"EXAMPLE.COM"}}`,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedBody:   refusal("Name is already in use"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			fake.SeedZone("example.com")

			response, answer := zoneCall(t, fake, http.MethodPost, "/api/dns_zones", tt.account, tt.body)

			assert.Equal(t, tt.expectedStatus, response.StatusCode)
			if tt.expectedBody != "" {
				assert.JSONEq(t, tt.expectedBody, answer)
			} else {
				assert.Equal(t, "HTTP Token: Access denied.", answer)
				assert.Equal(t, `Token realm="Application"`, response.Header.Get("WWW-Authenticate"))
			}
			assert.Equal(t, []string{"example.com"}, zoneNames(t, fake))
		})
	}
}

// refusal is the body of a zone create refused with text.
func refusal(text string) string {
	return fmt.Sprintf(`{"errors":[%q],"code":"invalid_zone"}`, text)
}

func TestFake_CreatesAZone(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "a name in capitals",
			body: `{"dns_zone":{"name":"EXAMPLE.ORG"}}`,
		},
		{
			name: "a name without the wrapper",
			body: `{"name":"example.org"}`,
		},
		{
			name: "a dnssec next to the name, which is not read",
			body: `{"dns_zone":{"name":"example.org","dnssec":true}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			seeded := fake.SeedZone("example.com")

			response, answer := zoneCall(t, fake, http.MethodPost, "/api/dns_zones", fakesuperspace.AccountID, tt.body)

			require.Equal(t, http.StatusOK, response.StatusCode, answer)
			actual := zoneOf(t, answer)
			assertHolds(t, map[string]any{
				"name":        "example.org",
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
			assert.Equal(t, []string{"example.com", "example.org"}, zoneNames(t, fake))
			assert.Equal(t, actual, read(t, fake, zonePath(idOf(t, actual)))["dns_zone"])
		})
	}
}

func TestFake_SwitchesDNSSEC(t *testing.T) {
	fake := fakesuperspace.New(t)
	made := createZone(t, fake, "example.org")
	zoneID := idOf(t, made)
	create(t, fake, zoneID, map[string]any{"name": "www", "value": "192.0.2.1"})

	signed := switchDNSSEC(t, fake, zoneID, `{"dns_zone":{"dnssec":true}}`)
	listed := listZones(t, fake, "")[0]
	unsigned := switchDNSSEC(t, fake, zoneID, `{"dns_zone":{"dnssec":false}}`)

	key, ok := signed["dnssec_data"].(map[string]any)
	require.True(t, ok, signed)
	assert.Equal(t, true, signed["dnssec"])
	assert.Len(t, signed["records"], 1)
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
	assert.NotEqual(t, made["updated_at"], signed["updated_at"])
	assert.Equal(t, key, listed.(map[string]any)["dnssec_data"])

	assert.Equal(t, false, unsigned["dnssec"])
	assert.Nil(t, unsigned["dnssec_data"])
	assert.Len(t, unsigned["records"], 1)
}

func TestFake_ASecondOnKeepsTheKey(t *testing.T) {
	fake := fakesuperspace.New(t)
	zoneID := idOf(t, createZone(t, fake, "example.org"))
	on := `{"dns_zone":{"dnssec":true}}`

	first := switchDNSSEC(t, fake, zoneID, on)
	second := switchDNSSEC(t, fake, zoneID, on)
	switchDNSSEC(t, fake, zoneID, `{"dns_zone":{"dnssec":false}}`)
	third := switchDNSSEC(t, fake, zoneID, on)

	assert.Equal(t, first["dnssec_data"], second["dnssec_data"])
	assert.Equal(t, first["updated_at"], second["updated_at"])
	assert.NotEqual(t, first["dnssec_data"].(map[string]any)["KeyTag"], third["dnssec_data"].(map[string]any)["KeyTag"])
}

func TestFake_ASwitchReadsItsBody(t *testing.T) {
	tests := []struct {
		name           string
		body           string
		expectedStatus int
		expectedBody   string
		expectedSigned bool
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
			name:           "null",
			body:           `{"dns_zone":{"dnssec":null}}`,
			expectedStatus: http.StatusInternalServerError,
			expectedBody:   `{"status":500,"error":"Internal Server Error"}`,
		},
		{
			name:           "a member the API does not know",
			body:           `{"dns_zone":{"bogus":1}}`,
			expectedStatus: http.StatusOK,
		},
		{
			name:           "a name, which a change cannot set",
			body:           `{"dns_zone":{"name":"example.net"}}`,
			expectedStatus: http.StatusOK,
		},
		{
			name:           "true as a text",
			body:           `{"dns_zone":{"dnssec":"true"}}`,
			expectedStatus: http.StatusOK,
		},
		{
			name:           "a switch without the wrapper",
			body:           `{"dnssec":true}`,
			expectedStatus: http.StatusOK,
			expectedSigned: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := fakesuperspace.New(t)
			zoneID := idOf(t, createZone(t, fake, "example.org"))

			response, answer := zoneCall(t, fake, http.MethodPatch, zonePath(zoneID), "", tt.body)

			assert.Equal(t, tt.expectedStatus, response.StatusCode)
			if tt.expectedBody != "" {
				assert.JSONEq(t, tt.expectedBody, answer)
			}

			after := read(t, fake, zonePath(zoneID))["dns_zone"].(map[string]any)
			assert.Equal(t, "example.org", after["name"])
			assert.Equal(t, tt.expectedSigned, after["dnssec"])
		})
	}

	t.Run("an ID no zone has", func(t *testing.T) {
		fake := fakesuperspace.New(t)

		response, answer := zoneCall(t, fake, http.MethodPatch, zonePath("0b000000-0000-4000-8000-00000000ffff"), "", `{"dns_zone":{"dnssec":true}}`)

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
				switchDNSSEC(t, fake, zoneID, `{"dns_zone":{"dnssec":true}}`)
			}

			response, answer := zoneCall(t, fake, http.MethodDelete, zonePath(zoneID), "", "")

			assert.Equal(t, http.StatusAccepted, response.StatusCode)
			assert.Equal(t, "application/json", response.Header.Get("Content-Type"))
			assert.Empty(t, answer)
			assert.Equal(t, []string{"example.com"}, zoneNames(t, fake))
			for _, gone := range []string{zonePath(zoneID), recordsPath(zoneID), recordPath(zoneID, recordID)} {
				after, _ := zoneCall(t, fake, http.MethodGet, gone, "", "")
				assert.Equal(t, http.StatusNotFound, after.StatusCode, gone)
			}

			again, _ := zoneCall(t, fake, http.MethodDelete, zonePath(zoneID), "", "")
			remade := createZone(t, fake, "example.org")

			assert.Equal(t, http.StatusNotFound, again.StatusCode)
			assert.NotEqual(t, zoneID, remade["id"])
			assert.Empty(t, remade["records"])
			assert.Equal(t, false, remade["dnssec"])
		})
	}
}

func TestFake_AZoneOfASiteOrARedirectRefusesItsDelete(t *testing.T) {
	fake := fakesuperspace.New(t)
	withSite := fake.SeedZone("example.com")
	fake.SeedRecord(withSite.ID, models.Record{
		Name:  "www",
		Value: "192.0.2.1",
		Site:  json.RawMessage(`{"id":"0d000000-0000-4000-8000-000000000001"}`),
	})
	withRedirect := fake.SeedZone("example.net")
	fake.LockForRedirect(withRedirect.ID, seedAddress(fake, withRedirect.ID).ID)

	site, siteAnswer := zoneCall(t, fake, http.MethodDelete, zonePath(withSite.ID), "", "")
	redirect, redirectAnswer := zoneCall(t, fake, http.MethodDelete, zonePath(withRedirect.ID), "", "")

	assert.Equal(t, http.StatusUnprocessableEntity, site.StatusCode)
	assert.JSONEq(t, `{"errors":["Unable to delete, has linked sites."]}`, siteAnswer)
	assert.Equal(t, http.StatusUnprocessableEntity, redirect.StatusCode)
	assert.JSONEq(t, `{"errors":["Unable to delete, has redirects."]}`, redirectAnswer)
	assert.Equal(t, []string{"example.com", "example.net"}, zoneNames(t, fake))
}
