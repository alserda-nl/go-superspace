package e2e

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/alserda-nl/go-superspace/client"
	"github.com/alserda-nl/go-superspace/models"
)

type zonesStage struct {
	*stage

	found  *models.Zone
	listed []models.Zone
}

func newZonesStage(t *testing.T) (*zonesStage, *zonesStage, *zonesStage) {
	s := &zonesStage{stage: newStage(t)}

	return s, s, s
}

func (s *zonesStage) and() *zonesStage { return s }

func (s *zonesStage) a_second_zone_of_the_same_name() *zonesStage {
	s.target.fake.SeedZone(s.target.zone.Name)
	return s
}

func (s *zonesStage) n_more_zones(count int) *zonesStage {
	for number := range count {
		s.target.fake.SeedZone(fmt.Sprintf("zone-%d.example.org", number))
	}

	return s
}

func (s *zonesStage) a_signed_zone_in_the_fake() *zonesStage {
	if s.target.fake == nil {
		return s
	}

	zone := s.target.fake.SeedZone("signed.example.org")
	_, err := s.client.Zones.SetDNSSEC(s.t.Context(), zone.ID, true)
	s.require.NoError(err)
	return s
}

func (s *zonesStage) the_zone_is_looked_up(name string) *zonesStage {
	s.found, s.err = s.client.Zones.ByName(s.t.Context(), name)
	return s
}

func (s *zonesStage) the_zones_are_listed() *zonesStage {
	s.listed, s.err = s.client.Zones.List(s.t.Context())
	return s
}

func (s *zonesStage) the_zone_is_read() *zonesStage {
	s.found, s.err = s.client.Zones.Get(s.t.Context(), s.target.zone.ID)
	return s
}

func (s *zonesStage) the_zone_is_found() *zonesStage {
	s.require.NoError(s.err)
	s.assert.Equal(s.target.zone.ID, s.found.ID)
	return s
}

func (s *zonesStage) no_zone_is_found() *zonesStage {
	s.assert.ErrorIs(s.err, client.ErrZoneNotFound)
	return s
}

func (s *zonesStage) the_name_is_ambiguous() *zonesStage {
	s.assert.ErrorIs(s.err, client.ErrAmbiguousZone)
	return s
}

func (s *zonesStage) the_list_holds_n_zones(count int) *zonesStage {
	s.require.NoError(s.err)
	s.assert.Len(s.listed, count)
	return s
}

func (s *zonesStage) the_api_was_asked_n_times(count int) *zonesStage {
	s.assert.Len(s.sent(http.MethodGet), count)
	return s
}

func (s *zonesStage) it_has_its_nameservers_and_records() *zonesStage {
	s.require.NoError(s.err)
	s.assert.Equal(s.target.zone.Name, s.found.Name)
	s.assert.NotEmpty(s.found.Nameservers)
	s.assert.Subset(s.found.Records, s.target.zone.Records)
	return s
}

// Zones without a key that can be read are counted, not named: at the real API they are the account's own.
func (s *zonesStage) every_signed_zone_has_its_key() *zonesStage {
	s.require.NoError(s.err)

	signed, withoutKey := 0, 0
	for _, zone := range s.listed {
		if !zone.DNSSEC {
			continue
		}
		signed++
		if zone.DNSSECKey() == nil {
			withoutKey++
		}
	}
	if signed == 0 && s.target.fake == nil {
		s.t.Skip("the key reaches no signed zone")
	}

	s.assert.Positive(signed)
	s.assert.Zero(withoutKey, "signed zones whose key cannot be read, of %d", signed)
	return s
}
