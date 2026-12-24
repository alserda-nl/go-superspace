package client

import (
	"context"
	"errors"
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
	// zonesPerPage is the largest page of zones, 100 by the API's documentation.
	zonesPerPage = 100
	// defaultPage is the page the API gives when it does not read per_page, so a shorter first page
	// is the whole list under either size.
	defaultPage = 50
	// zoneKey is the member one zone comes in.
	zoneKey = "dns_zone"
)

// ZonesArea holds the calls for zones.
type ZonesArea struct {
	client *Client
}

// List returns every zone, without its records and name servers. The list is read in pages, so a
// zone deleted between two of them can keep another out of the result.
// A page size below the API's own default is not noticed: the list then ends after its first page.
func (a *ZonesArea) List(ctx context.Context) ([]models.Zone, error) {
	var zones []models.Zone
	seen := map[string]bool{}
	firstPage := 0
	for page := 1; ; page++ {
		query := url.Values{
			"page":     {strconv.Itoa(page)},
			"per_page": {strconv.Itoa(zonesPerPage)},
		}
		listed, err := callFor[[]models.Zone](ctx, a.client, http.MethodGet, []string{zonesKey}, query, nil, zonesKey, "id")
		if err != nil {
			return nil, fmt.Errorf("reading page %d of the zones: %w", page, err)
		}

		before := len(zones)
		for _, zone := range listed {
			if !seen[zone.ID] {
				seen[zone.ID] = true
				zones = append(zones, zone)
			}
		}

		if page == 1 {
			firstPage = len(listed)
		}

		switch {
		case len(listed) == 0, page == 1 && firstPage < defaultPage, len(listed) < firstPage:
			return zones, nil
		case len(zones) == before:
			return nil, errors.New("superspace: the API returned a page of zones with no new zone on it, so the list cannot be read whole")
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

	return ZoneByName(zones, name)
}

// ZoneByName returns the one zone of zones with this name, whatever its capitals and with or without a dot at its end.
// It returns ErrZoneNotFound for none and ErrAmbiguousZone for more than one, with their IDs.
func ZoneByName(zones []models.Zone, name string) (*models.Zone, error) {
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
	return callFor[*models.Zone](ctx, a.client, http.MethodGet, []string{zonesKey, zoneID}, nil, nil, zoneKey, "id", "records")
}
