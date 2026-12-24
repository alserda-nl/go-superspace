package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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

func TestZonesList_EndsOnAPageWithoutANewZone(t *testing.T) {
	requests := 0
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{"dns_zones": zonesFrom(1, 100)})
	})

	zones, err := client.Zones.List(t.Context())

	require.NoError(t, err)
	assert.Len(t, zones, 100)
	assert.Equal(t, 2, requests)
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
	assert.EqualError(t, err, "superspace: GET /api/dns_zones: 500 Internal Server Error")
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
