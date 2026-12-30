package e2e

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/alserda-nl/go-superspace/client"
	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// targetStage checks a second zone of the fake as a target, and the guard that keeps the scenarios
// to the test zone.
type targetStage struct {
	*stage

	zone models.Zone
	// guard is a guard of its own, whose test zone the scenario names.
	guard guard
	// passed holds the requests that guard sent on.
	passed []string
	// clientErr is the error of a client's call, next to err.
	clientErr error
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

func (s *targetStage) the_test_zone_at_the_real_api(zoneID string) *targetStage {
	s.guard = guard{
		zoneID: func() string {
			return zoneID
		},
		next: transportFunc(func(request *http.Request) (*http.Response, error) {
			s.passed = append(s.passed, fmt.Sprintf("%s %s", request.Method, request.URL))

			return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
		}),
	}
	return s
}

func (s *targetStage) the_guard_gets(method, address string) *targetStage {
	request, err := http.NewRequestWithContext(s.t.Context(), method, address, http.NoBody)
	s.require.NoError(err)

	return s.the_guard_is_sent(request)
}

func (s *targetStage) the_guard_gets_a_record_of_the_test_zone_that_is_sent_as(opaque string) *targetStage {
	request, err := http.NewRequestWithContext(s.t.Context(), http.MethodDelete, "https://control.superspace.nl/api/dns_zones/test-zone/records/r", http.NoBody)
	s.require.NoError(err)
	request.URL.Opaque = opaque

	return s.the_guard_is_sent(request)
}

func (s *targetStage) the_guard_is_sent(request *http.Request) *targetStage {
	response, err := (&http.Client{Transport: s.guard}).Do(request)
	if err == nil {
		s.require.NoError(response.Body.Close())
	}

	s.err = err
	return s
}

func (s *targetStage) it_was_sent() *targetStage {
	s.require.NoError(s.err)
	s.assert.Len(s.passed, 1)
	return s
}

func (s *targetStage) it_was_refused() *targetStage {
	s.assert.ErrorContains(s.err, refusedByTheGuard)
	s.assert.Empty(s.passed)
	return s
}

// The name ends in .invalid, which no resolver knows: without the guard the two requests end in
// another error, and still reach nothing.
func (s *targetStage) a_client_and_raws_sender_delete_a_zone_outside_this_machine() *targetStage {
	const (
		elsewhere = "https://example.invalid/api"
		zone      = "https://example.invalid/api/dns_zones/z"
	)

	s.clientErr = s.newClient(fakesuperspace.APIKey, client.WithEndpoint(elsewhere)).Zones.Delete(s.t.Context(), "z")

	request, err := http.NewRequestWithContext(s.t.Context(), http.MethodDelete, zone, http.NoBody)
	s.require.NoError(err)

	response, err := sender().Do(request)
	if err == nil {
		s.require.NoError(response.Body.Close())
	}

	s.err = err
	return s
}

func (s *targetStage) the_guard_refused_both() *targetStage {
	s.assert.ErrorContains(s.clientErr, refusedByTheGuard)
	s.assert.ErrorContains(s.err, refusedByTheGuard)
	return s
}

func (s *targetStage) the_client_says_that_nothing_was_sent() *targetStage {
	s.assert.NotContains(s.clientErr.Error(), "the API may have")
	return s
}

// transportFunc is a transport made of one function.
type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}
