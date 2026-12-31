package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/alserda-nl/go-superspace/client"
	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// firstKeyTag is the key tag of the first key a fake gives out; its next key carries the next number.
const firstKeyTag = 10001

// zoneWritesStage makes, signs and deletes zones of its own. It runs against the fake only: at the
// real API these calls would change the zones of an account.
type zoneWritesStage struct {
	*stage

	// zoneID is the ID of the zone the scenario made.
	zoneID string
	// answered is the zone as the last create or switch returned it.
	answered *models.Zone
}

func newZoneWritesStage(t *testing.T) (*zoneWritesStage, *zoneWritesStage, *zoneWritesStage) {
	skipUnlessFake(t)
	s := &zoneWritesStage{stage: newStage(t)}

	return s, s, s
}

func (s *zoneWritesStage) and() *zoneWritesStage { return s }

func (s *zoneWritesStage) a_zone(name string) *zoneWritesStage {
	s.a_zone_is_created(name)
	s.require.NoError(s.err)
	s.mark = len(s.target.fake.Requests())
	return s
}

func (s *zoneWritesStage) a_record_in_it() *zoneWritesStage {
	s.target.fake.SeedRecord(s.zoneID, models.Record{
		Type:  models.TypeA,
		Name:  "www",
		Value: "192.0.2.1",
		TTL:   300,
	})

	return s
}

func (s *zoneWritesStage) the_next_write_is_carried_out_and_answered_500() *zoneWritesStage {
	s.target.fake.FailNextAfterWrite(http.StatusInternalServerError, 1)
	return s
}

func (s *zoneWritesStage) a_zone_is_created(name string) *zoneWritesStage {
	s.answered, s.err = s.client.Zones.Create(s.t.Context(), fakesuperspace.AccountID, name)
	if s.err == nil {
		s.zoneID = s.answered.ID
	}

	return s
}

func (s *zoneWritesStage) it_is_signed() *zoneWritesStage {
	s.answered, s.err = s.client.Zones.SetDNSSEC(s.t.Context(), s.zoneID, true)
	return s
}

func (s *zoneWritesStage) it_is_unsigned() *zoneWritesStage {
	s.answered, s.err = s.client.Zones.SetDNSSEC(s.t.Context(), s.zoneID, false)
	return s
}

func (s *zoneWritesStage) it_is_deleted() *zoneWritesStage {
	s.err = s.client.Zones.Delete(s.t.Context(), s.zoneID)
	return s
}

func (s *zoneWritesStage) it_is_new_and_called(name string) *zoneWritesStage {
	s.require.NoError(s.err)
	s.assert.Equal(name, s.answered.Name)
	s.assert.NotEqual(s.target.zone.ID, s.answered.ID)
	s.assert.Empty(s.answered.Records)
	s.assert.NotEmpty(s.answered.Nameservers)
	s.assert.Equal(fakesuperspace.AccountID, s.answered.Account.ID)

	return s.it_has_no_key()
}

func (s *zoneWritesStage) it_has_a_key() *zoneWritesStage {
	s.require.NoError(s.err)
	s.assert.True(s.answered.DNSSEC)

	key := s.answered.DNSSECKey()
	s.require.NotNil(key)
	s.assert.True(strings.HasPrefix(key.DSRecord, fmt.Sprintf("%s. 3600 IN DS ", s.answered.Name)), key.DSRecord)
	return s
}

func (s *zoneWritesStage) it_has_no_key() *zoneWritesStage {
	s.require.NoError(s.err)
	s.assert.False(s.answered.DNSSEC)
	s.assert.Nil(s.answered.DNSSECKey())
	return s
}

func (s *zoneWritesStage) it_is_gone() *zoneWritesStage {
	s.require.NoError(s.err)

	_, err := s.client.Zones.Get(s.t.Context(), s.zoneID)
	s.assert.ErrorIs(err, client.ErrNotFound)
	return s
}

func (s *zoneWritesStage) a_zone_made_again_under_its_name_holds_nothing() *zoneWritesStage {
	again, err := s.client.Zones.Create(s.t.Context(), fakesuperspace.AccountID, s.answered.Name)
	s.require.NoError(err)

	zone, err := s.client.Zones.Get(s.t.Context(), again.ID)
	s.require.NoError(err)
	s.assert.NotEqual(s.zoneID, zone.ID)
	s.assert.Empty(zone.Records)
	return s
}

func (s *zoneWritesStage) the_name_is_refused() *zoneWritesStage {
	refusal := s.checkRefusal(http.StatusUnprocessableEntity)
	s.assert.Equal("invalid_zone", refusal.Code)
	s.assert.Equal([]string{"Name is already in use"}, refusal.Messages)
	return s
}

func (s *zoneWritesStage) the_list_holds_one_zone_called(name string) *zoneWritesStage {
	zones, err := s.client.Zones.List(s.t.Context())
	s.require.NoError(err)

	found, err := client.ZoneByName(zones, name)
	s.require.NoError(err)
	s.assert.Equal(name, found.Name)
	return s
}

func (s *zoneWritesStage) the_switch_was_sent_twice() *zoneWritesStage {
	s.assert.Len(s.sent(http.MethodPatch), 2)
	return s
}

func (s *zoneWritesStage) the_zone_holds_the_key_of_the_first_attempt() *zoneWritesStage {
	zone, err := s.client.Zones.Get(s.t.Context(), s.zoneID)
	s.require.NoError(err)
	s.require.NotNil(zone.DNSSECKey(), "the zone read back has no key: %s", zone.DNSSECData)
	s.assert.Equal(s.answered.DNSSECKey(), zone.DNSSECKey())
	s.assert.Equal(firstKeyTag, zone.DNSSECKey().KeyTag)
	return s
}

func (s *zoneWritesStage) the_zone_may_have_been_made() *zoneWritesStage {
	s.assert.ErrorIs(s.err, client.ErrMaybeStored)
	return s
}

func (s *zoneWritesStage) the_create_was_sent_once() *zoneWritesStage {
	s.assert.Len(s.sent(http.MethodPost), 1)
	return s
}
