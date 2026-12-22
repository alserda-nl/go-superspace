package fakesuperspace_test

import (
	"fmt"
	"net/http"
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
			name:     "no page size",
			query:    "",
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
		assert.NotContains(t, fields, "records")
		assert.NotContains(t, fields, "nameservers")
		actual = append(actual, fields["name"])
	}
	assert.Equal(t, []any{"a-b.example.com", "ab.example.com", "a-c.example.com", "a.d.example.com"}, actual)
}

func TestFake_AZoneReadHoldsItsRecordsAndNameservers(t *testing.T) {
	fake := fakesuperspace.New(t)
	seeded := fake.SeedZone("example.com")
	empty := readZoneRecords(t, fake, seeded.ID)
	before := read(t, fake, zonePath(seeded.ID))["dns_zone"]

	status, _ := send(t, fake, http.MethodPost, recordsPath(seeded.ID), map[string]any{"name": "www", "value": "192.0.2.1"})

	require.Equal(t, http.StatusOK, status)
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
	assert.Equal(t, before.(map[string]any)["updated_at"], actual.(map[string]any)["updated_at"])
	assert.Regexp(t, `^[0-9a-f]{8}-0000-4000-8000-[0-9a-f]{12}$`, seeded.ID)
}
