package client

import (
	"encoding/json"
	"fmt"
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
