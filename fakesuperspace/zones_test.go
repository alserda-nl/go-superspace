package fakesuperspace_test

import (
	"fmt"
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
