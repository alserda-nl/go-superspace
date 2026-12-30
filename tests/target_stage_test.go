package e2e

import (
	"net/http"
	"testing"

	"github.com/alserda-nl/go-superspace/client"
	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// targetStage checks a second zone of the fake as a target.
type targetStage struct {
	*stage

	zone models.Zone
	// guarded is a client as the scenarios get it at the real API.
	guarded *client.Client
	// refusals are the errors of its zone writes.
	refusals []error
}

func newTargetStage(t *testing.T) (*targetStage, *targetStage, *targetStage) {
	skipUnlessFake(t)
	s := &targetStage{stage: newStage(t)}

	return s, s, s
}

func (s *targetStage) and() *targetStage { return s }

func (s *targetStage) a_zone_without_a_marker(name string) *targetStage {
	s.zone = s.target.fake.SeedZone(name)
	return s
}

func (s *targetStage) a_zone_with_a_marker(name, value string) *targetStage {
	s.a_zone_without_a_marker(name)
	return s.it_holds(models.Record{
		Type:  models.TypeTXT,
		Name:  markerName,
		Value: value,
	})
}

func (s *targetStage) it_holds(record models.Record) *targetStage {
	s.target.fake.SeedRecord(s.zone.ID, record)
	return s
}

func (s *targetStage) it_is_checked_as(name string) *targetStage {
	zone, err := s.client.Zones.Get(s.t.Context(), s.zone.ID)
	s.require.NoError(err)

	s.err = checkTestZone(*zone, name)
	return s
}

func (s *targetStage) the_marker_is_changed() *targetStage {
	value := "other"
	s.err = s.change(s.t.Context(), s.target.zone.Records[0].ID, models.RecordUpdate{Value: &value})
	return s
}

func (s *targetStage) the_marker_is_deleted() *targetStage {
	s.err = s.delete(s.t.Context(), s.target.zone.Records[0].ID)
	return s
}

func (s *targetStage) it_is_refused_because(reason string) *targetStage {
	s.assert.ErrorContains(s.err, reason)
	return s
}

func (s *targetStage) nothing_was_written() *targetStage {
	s.nothingWasWritten()
	return s
}

func (s *targetStage) a_client_as_the_scenarios_get_it_at_the_real_api() *targetStage {
	s.guarded = s.newClient(s.target.key(), withoutZoneWrites())
	return s
}

func (s *targetStage) it_creates_signs_and_deletes_a_zone() *targetStage {
	_, createErr := s.guarded.Zones.Create(s.t.Context(), fakesuperspace.AccountID, "example.org")
	_, signErr := s.guarded.Zones.SetDNSSEC(s.t.Context(), s.target.zone.ID, true)
	deleteErr := s.guarded.Zones.Delete(s.t.Context(), s.target.zone.ID)

	s.refusals = []error{createErr, signErr, deleteErr}
	return s
}

func (s *targetStage) each_is_refused_before_a_request() *targetStage {
	for _, err := range s.refusals {
		s.assert.ErrorContains(err, "would change a zone at the real API")
	}

	s.nothingWasWritten()
	return s
}

func (s *targetStage) only_a_request_that_changes_a_zone_is_refused() *targetStage {
	requests := []struct {
		method   string
		path     string
		expected bool
	}{
		{method: http.MethodPost, path: "/api/dns_zones", expected: true},
		{method: http.MethodPatch, path: "/api/dns_zones/z", expected: true},
		{method: http.MethodDelete, path: "/api/dns_zones/z", expected: true},
		{method: http.MethodPut, path: "/api/dns_zones/z", expected: true},
		{method: http.MethodPost, path: "/dns_zones", expected: true},
		{method: http.MethodDelete, path: "/dns_zones/z?force=1", expected: true},
		{method: http.MethodGet, path: "/api/dns_zones"},
		{method: http.MethodGet, path: "/api/dns_zones/z"},
		{method: http.MethodPost, path: "/api/dns_zones/z/records"},
		{method: http.MethodPatch, path: "/api/dns_zones/z/records/r"},
		{method: http.MethodDelete, path: "/api/dns_zones/z/records/r"},
		{method: http.MethodDelete, path: "/api/nope"},
	}

	for _, request := range requests {
		s.assert.Equal(request.expected, writesZone(request.method, request.path), "%s %s", request.method, request.path)
	}

	return s
}
