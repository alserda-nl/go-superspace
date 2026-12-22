package e2e

import (
	"net/http"
	"strconv"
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
		s.target.fake.SeedZone("zone-" + strconv.Itoa(number) + ".example.org")
	}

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
