package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/models"
)

// zonesFrom returns count zones, numbered from first.
func zonesFrom(first, count int) []models.Zone {
	zones := make([]models.Zone, 0, count)
	for number := first; number < first+count; number++ {
		zones = append(zones, models.Zone{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", number)})
	}

	return zones
}

func TestZonesList_FailsOnAPageWithoutANewZone(t *testing.T) {
	requests := 0
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": zonesFrom(1, 100)})
	})

	zones, err := client.Zones.List(t.Context())

	assert.Nil(t, zones)
	assert.EqualError(t, err, "superspace: the API returned a page of zones with no new zone on it, so the list cannot be read whole")
	assert.Equal(t, 2, requests)
}

func TestZonesList_ReadsUntilThePageThatEndsTheList(t *testing.T) {
	cases := []struct {
		name string
		// size is how many zones the server gives a page.
		size             int
		zones            int
		expectedRequests int
	}{
		{
			name:             "no zones",
			size:             100,
			expectedRequests: 1,
		},
		{
			name:             "a server that gives 50 a page",
			size:             50,
			zones:            120,
			expectedRequests: 3,
		},
		{
			name:             "a first page of 60",
			size:             100,
			zones:            60,
			expectedRequests: 2,
		},
		{
			name:             "a first page of 49",
			size:             100,
			zones:            49,
			expectedRequests: 1,
		},
		{
			name:             "two whole pages",
			size:             100,
			zones:            200,
			expectedRequests: 3,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			requests := 0
			all := zonesFrom(1, testCase.zones)
			client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests++
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				from := min((page-1)*testCase.size, len(all))
				_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": all[from:min(from+testCase.size, len(all))]})
			})

			actual, err := client.Zones.List(t.Context())

			require.NoError(t, err)
			assert.Len(t, actual, testCase.zones)
			assert.Equal(t, testCase.expectedRequests, requests)
		})
	}
}

func TestZonesList_ReturnsAZoneOnce(t *testing.T) {
	var pages []string
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		pages = append(pages, r.URL.RawQuery)
		zones := zonesFrom(1, 100)
		if r.URL.Query().Get("page") == "2" {
			zones = zonesFrom(100, 2)
		}

		_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": zones})
	})

	zones, err := client.Zones.List(t.Context())

	require.NoError(t, err)
	assert.Equal(t, zonesFrom(1, 101), zones)
	assert.Equal(t, []string{"page=1&per_page=100", "page=2&per_page=100"}, pages)
}

func TestZonesList_FailsWhenALaterPageDoes(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}

		_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": zonesFrom(1, 100)})
	}, WithMaxRetries(0))

	zones, err := client.Zones.List(t.Context())

	assert.Nil(t, zones, "a part of the list would read as the whole")
	assert.EqualError(t, err, "reading page 2 of the zones: superspace: GET /api/dns_zones: 500 Internal Server Error")
}

func TestZonesByName_TakesTheWholeName(t *testing.T) {
	cases := []struct {
		name       string
		asked      string
		expectedID string
		expected   string
	}{
		{
			name:       "a name as listed",
			asked:      "example.org",
			expectedID: "org",
		},
		{
			name:       "a name listed with a dot at its end, in other capitals",
			asked:      "Example.NET",
			expectedID: "net",
		},
		{
			name:       "a name asked for with a dot at its end",
			asked:      "example.org.",
			expectedID: "org",
		},
		{
			name:     "a name that only ends as a listed one does",
			asked:    "example.com",
			expected: `superspace: no zone with that name: "example.com", among the 5 zones the key reaches`,
		},
		{
			name:     "a name that two zones have",
			asked:    "twice.example.com",
			expected: `superspace: more than one zone with that name: "twice.example.com", with the IDs first and second`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			requests := 0
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				requests++
				_, _ = io.WriteString(w, `{"dns_zones":[
					{"id":"other","name":"notexample.com"},
					{"id":"org","name":"example.org"},
					{"id":"net","name":"example.net."},
					{"id":"first","name":"twice.example.com"},
					{"id":"second","name":"Twice.example.com"}
				]}`)
			})

			actual, err := client.Zones.ByName(t.Context(), testCase.asked)

			assert.Equal(t, 1, requests, "the list and nothing else")
			if testCase.expected != "" {
				assert.Nil(t, actual)
				assert.EqualError(t, err, testCase.expected)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, testCase.expectedID, actual.ID)
		})
	}
}

func TestZonesByName_FailsWhenTheListDoes(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	actual, err := client.Zones.ByName(t.Context(), "example.com")

	assert.Nil(t, actual)
	assert.ErrorIs(t, err, ErrUnauthorized)
}

func TestZoneByName_PicksTheOneZoneWithThatName(t *testing.T) {
	zones := []models.Zone{
		{ID: "org", Name: "example.org"},
		{ID: "first", Name: "twice.example.com"},
		{ID: "second", Name: "Twice.example.com."},
	}

	found, foundErr := ZoneByName(zones, "Example.ORG.")
	none, noneErr := ZoneByName(zones, "example.net")
	twice, twiceErr := ZoneByName(zones, "twice.example.com")

	require.NoError(t, foundErr)
	assert.Equal(t, &zones[0], found)
	assert.NotSame(t, &zones[0], found)
	assert.Nil(t, none)
	assert.ErrorIs(t, noneErr, ErrZoneNotFound)
	assert.EqualError(t, noneErr, `superspace: no zone with that name: "example.net", among the 3 zones the key reaches`)
	assert.Nil(t, twice)
	assert.ErrorIs(t, twiceErr, ErrAmbiguousZone)
	assert.EqualError(t, twiceErr, `superspace: more than one zone with that name: "twice.example.com", with the IDs first and second`)
}
