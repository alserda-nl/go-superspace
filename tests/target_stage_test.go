package e2e

import (
	"testing"

	"github.com/alserda-nl/go-superspace/models"
)

// targetStage checks a second zone of the fake as a target.
type targetStage struct {
	*stage

	zone models.Zone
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
