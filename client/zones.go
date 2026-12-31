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
	// zoneKey is the member one zone comes in, in a request and in an answer.
	zoneKey = "dns_zone"
	// accountHeader carries the ID of the account a zone is created in.
	accountHeader = "X-Auth-Account"
	// dnssecMember says in a request and in an answer whether a zone is signed.
	dnssecMember = "dnssec"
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
		listed, err := callFor[[]models.Zone](ctx, a.client, http.MethodGet, []string{zonesKey}, query, nil, zonesKey, "id", dnssecMember)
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
	return wholeZone(a.client.call(ctx, http.MethodGet, zonePath(zoneID), nil, nil, nil))
}

// Create makes a zone in the account and returns it as the API made it, without records and unsigned.
// accountID is the Account.ID of a zone the account holds, and name a registrable name such as example.com.
// After an error that is ErrMaybeStored the zone may exist: look for its name in List first.
func (a *ZonesArea) Create(ctx context.Context, accountID, name string) (*models.Zone, error) {
	zone, err := a.create(ctx, accountID, name)
	if err != nil {
		// Every create has the same path, so the error names what this one asked for.
		return nil, fmt.Errorf("creating the zone %q in the account %q: %w", a.client.hide(name), a.client.hide(accountID), err)
	}

	return zone, nil
}

// create checks that the account ID can travel in a header, and sends the create.
func (a *ZonesArea) create(ctx context.Context, accountID, name string) (*models.Zone, error) {
	if accountID == "" || strings.ContainsFunc(accountID, spaceOrControl) {
		return nil, fmt.Errorf("%w: the account ID is empty, or holds white space or a control character, such as a line break at its end", ErrInvalidArgument)
	}

	header := http.Header{accountHeader: {accountID}}
	body := map[string]any{zoneKey: map[string]string{nameMember: name}}

	zone, err := wholeZone(a.client.call(ctx, http.MethodPost, []string{zonesKey}, nil, header, body))
	if errors.Is(err, ErrUnauthorized) {
		return nil, fmt.Errorf("%w; the API answers this way too for an account ID it does not know", err)
	}

	return zone, err
}

// SetDNSSEC switches the signing of a zone and returns the zone as the API answers; it fails when that
// answer does not show the zone as asked. Each signing gives a new key. Unsigning makes the name fail for
// validating resolvers while the registry holds a DS record for it, or a resolver remembers one.
func (a *ZonesArea) SetDNSSEC(ctx context.Context, zoneID string, on bool) (*models.Zone, error) {
	state := "on"
	if !on {
		state = "off"
	}
	body := map[string]any{zoneKey: map[string]bool{dnssecMember: on}}

	got, err := a.client.call(ctx, http.MethodPatch, zonePath(zoneID), nil, nil, body)
	zone, err := wholeZone(got, err)

	// The API answers a change it does not read with a success too.
	if err == nil && zone.DNSSEC != on {
		err = got.errorf("%s shows the zone with dnssec %t", got.describe(), zone.DNSSEC)
	}
	if err != nil {
		return nil, fmt.Errorf("switching DNSSEC %s: %w", state, err)
	}

	return zone, nil
}

// Delete removes a zone and every record in it: the name stops resolving, and fails for validating
// resolvers while the registry holds a DS record for it, or a resolver remembers one. It is sent again
// after a 5xx, so ErrNotFound can mean that this call removed the zone.
func (a *ZonesArea) Delete(ctx context.Context, zoneID string) error {
	return a.client.callWithoutResult(ctx, http.MethodDelete, zonePath(zoneID), nil)
}

// zonePath is the path of one zone.
func zonePath(zoneID string) []string {
	return []string{zonesKey, zoneID}
}

// wholeZone returns the zone of an answer that gives one with its records, or the error of its call.
func wholeZone(got *answer, err error) (*models.Zone, error) {
	if err != nil {
		return nil, err
	}

	return memberAs[*models.Zone](got, zoneKey, "id", "records", dnssecMember)
}
