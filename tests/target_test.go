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

func TestTarget_AZoneWithoutItsMarkerIsRefused(t *testing.T) {
	cases := []struct {
		name      string
		marker    string
		checkedAs string
		reason    string
	}{
		{
			name:      "no marker",
			checkedAs: "example.net",
			reason:    "has no TXT record",
		},
		{
			name:      "the marker of another zone",
			marker:    "example.com",
			checkedAs: "example.net",
			reason:    "has no TXT record",
		},
		{
			name:      "another name than asked for",
			marker:    "example.net",
			checkedAs: "example.org",
			reason:    `not "example.org"`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// Only a zone that carries its own name as the marker is written in.
			given, when, then := newTargetStage(t)

			if testCase.marker == "" {
				given.a_zone_without_a_marker("example.net")
			} else {
				given.a_zone_with_a_marker("example.net", testCase.marker)
			}

			when.it_is_checked_as(testCase.checkedAs)

			then.it_is_refused_because(testCase.reason).
				and().nothing_was_written()
		})
	}
}

func TestTarget_LeftoversOfAnEarlierRunStopTheNext(t *testing.T) {
	cases := []struct {
		name   string
		record models.Record
	}{
		{
			name: "a label in a name",
			record: models.Record{
				Type:  models.TypeTXT,
				Name:  "x.t-0a1b2c",
				Value: "text",
			},
		},
		{
			name: "a label in a root record's value",
			record: models.Record{
				Type:  models.TypeTXT,
				Name:  "example.net",
				Value: "left by t-0a1b2c",
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// A run that died halfway left a record behind.
			given, when, then := newTargetStage(t)

			given.a_zone_with_a_marker("example.net", "example.net").
				and().it_holds(testCase.record)

			when.it_is_checked_as("example.net")

			then.it_is_refused_because("left by an earlier run").
				and().nothing_was_written()
		})
	}
}

func TestTarget_ARecordFromBeforeIsNeverChanged(t *testing.T) {
	// The marker was in the zone before the tests, so no step may touch it.
	_, when, then := newTargetStage(t)

	when.the_marker_is_changed()

	then.it_is_refused_because("was in the zone before the tests")

	// A delete is refused as a change is.
	when.the_marker_is_deleted()

	then.it_is_refused_because("was in the zone before the tests").
		and().nothing_was_written()
}
