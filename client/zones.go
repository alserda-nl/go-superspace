package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/alserda-nl/go-superspace/models"
)

// What the calls for zones ask for.
const (
	// zonesKey is both the path of the zones and the member of the list's answer.
	zonesKey = "dns_zones"
	// zonesPerPage is the largest page of zones the API gives.
	zonesPerPage = 100
)

// ZonesArea holds the calls for zones.
type ZonesArea struct {
	client *Client
}

// List returns every zone, without its records and name servers. A zone deleted while it reads
// can hide another one.
func (a *ZonesArea) List(ctx context.Context) ([]models.Zone, error) {
	var zones []models.Zone
	seen := map[string]bool{}
	for page := 1; ; page++ {
		query := url.Values{
			"page":     {strconv.Itoa(page)},
			"per_page": {strconv.Itoa(zonesPerPage)},
		}
		listed, err := callFor[[]models.Zone](ctx, a.client, http.MethodGet, []string{zonesKey}, query, nil, zonesKey, "id")
		if err != nil {
			return nil, err
		}

		before := len(zones)
		for _, zone := range listed {
			if !seen[zone.ID] {
				seen[zone.ID] = true
				zones = append(zones, zone)
			}
		}

		// A page without a new zone ends a list that would not end by itself.
		if len(listed) < zonesPerPage || len(zones) == before {
			return zones, nil
		}
	}
}

// ByName reads the whole list and returns the zone called name, in any case and with or without
// a dot at the end. Its records are not read: Get reads them. It fails with ErrZoneNotFound or
// ErrAmbiguousZone.
func (a *ZonesArea) ByName(ctx context.Context, name string) (*models.Zone, error) {
	zones, err := a.List(ctx)
	if err != nil {
		return nil, err
	}

	wanted := strings.TrimSuffix(name, ".")
	var found []models.Zone
	var ids []string
	for _, zone := range zones {
		if strings.EqualFold(strings.TrimSuffix(zone.Name, "."), wanted) {
			found = append(found, zone)
			ids = append(ids, zone.ID)
		}
	}

	switch len(found) {
	case 0:
		return nil, fmt.Errorf("%w: %q, among the %d zones the key reaches", ErrZoneNotFound, name, len(zones))
	case 1:
		return &found[0], nil
	default:
		return nil, fmt.Errorf("%w: %q, with the IDs %s", ErrAmbiguousZone, name, strings.Join(ids, " and "))
	}
}

// Get returns the zone with its name servers and records.
func (a *ZonesArea) Get(ctx context.Context, zoneID string) (*models.Zone, error) {
	return callFor[*models.Zone](ctx, a.client, http.MethodGet, []string{zonesKey, zoneID}, nil, nil, "dns_zone", "id", "records")
}
