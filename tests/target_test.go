package e2e

import (
	"net/http"
	"testing"

	"github.com/alserda-nl/go-superspace/models"
)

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

func TestTarget_OutsideThisMachineOnlyTheTestZonesRecordsAreWritten(t *testing.T) {
	cases := []struct {
		name         string
		method       string
		address      string
		expectedSent bool
	}{
		{
			name:         "a read of every zone",
			method:       http.MethodGet,
			address:      "https://control.superspace.nl/api/dns_zones",
			expectedSent: true,
		},
		{
			name:         "a read of another zone",
			method:       http.MethodGet,
			address:      "https://control.superspace.nl/api/dns_zones/other",
			expectedSent: true,
		},
		{
			name:         "a record made in the test zone",
			method:       http.MethodPost,
			address:      "https://control.superspace.nl/api/dns_zones/test-zone/records",
			expectedSent: true,
		},
		{
			name:         "a record changed in the test zone",
			method:       http.MethodPatch,
			address:      "https://control.superspace.nl/api/dns_zones/test-zone/records/r",
			expectedSent: true,
		},
		{
			name:         "a record deleted in the test zone",
			method:       http.MethodDelete,
			address:      "https://control.superspace.nl/api/dns_zones/test-zone/records/r",
			expectedSent: true,
		},
		{
			name:         "any request on this machine, where the fake is",
			method:       http.MethodDelete,
			address:      "http://127.0.0.1:1/api/dns_zones/other",
			expectedSent: true,
		},
		{
			name:    "a read on another host, which would get the key",
			method:  http.MethodGet,
			address: "https://example.org/api/dns_zones",
		},
		{
			name:    "a read at an address outside this machine",
			method:  http.MethodGet,
			address: "https://192.0.2.1/api/dns_zones",
		},
		{
			name:    "a read of the real API without TLS",
			method:  http.MethodGet,
			address: "http://control.superspace.nl/api/dns_zones",
		},
		{
			name:    "this machine by a name, which can point anywhere",
			method:  http.MethodDelete,
			address: "http://localhost:1/api/dns_zones/other",
		},
		{
			name:    "a zone made",
			method:  http.MethodPost,
			address: "https://control.superspace.nl/api/dns_zones",
		},
		{
			name:    "the test zone signed",
			method:  http.MethodPatch,
			address: "https://control.superspace.nl/api/dns_zones/test-zone",
		},
		{
			name:    "the test zone put, which is no read",
			method:  http.MethodPut,
			address: "https://control.superspace.nl/api/dns_zones/test-zone",
		},
		{
			name:    "the test zone deleted",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/dns_zones/test-zone",
		},
		{
			name:    "a record made in another zone",
			method:  http.MethodPost,
			address: "https://control.superspace.nl/api/dns_zones/other/records",
		},
		{
			name:    "a record deleted in another zone",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/dns_zones/other/records/r",
		},
		{
			name:    "a path that climbs out of the records",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/dns_zones/test-zone/records/..",
		},
		{
			name:    "a path that climbs out behind an escaped slash",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/dns_zones/test-zone/records/r%2F..%2F..",
		},
		{
			name:    "a record's ID with a backslash and dots",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/dns_zones/test-zone/records/..%5C..",
		},
		{
			name:    "the records with a slash at their end",
			method:  http.MethodPost,
			address: "https://control.superspace.nl/api/dns_zones/test-zone/records/",
		},
		{
			name:    "a doubled slash",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/dns_zones/test-zone/records//r",
		},
		{
			name:    "the test zone, with a record's path as a fragment",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/dns_zones/test-zone#/records/r",
		},
		{
			name:    "the test zone, with a letter of the path escaped",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/dns%5Fzones/test-zone",
		},
		{
			name:    "a path the API does not have",
			method:  http.MethodDelete,
			address: "https://control.superspace.nl/api/nope",
		},
		{
			name:    "the path of the records on another host",
			method:  http.MethodPost,
			address: "https://example.org/api/dns_zones/test-zone/records",
		},
		{
			name:    "the path of the records without TLS",
			method:  http.MethodPost,
			address: "http://control.superspace.nl/api/dns_zones/test-zone/records",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// The real API's key reaches every zone of its account, and a deleted zone takes its records along.
			given, when, then := newTargetStage(t)

			given.the_test_zone_at_the_real_api("test-zone")

			when.the_guard_gets(testCase.method, testCase.address)

			if testCase.expectedSent {
				then.it_was_sent()
			} else {
				then.it_was_refused()
			}
		})
	}
}

func TestTarget_AnAddressThatHidesWhatIsSentIsRefused(t *testing.T) {
	// Go sends a URL's Opaque in the place of its path, so such an address reads as one request and is another.
	given, when, then := newTargetStage(t)

	given.the_test_zone_at_the_real_api("test-zone")

	when.the_guard_gets_a_record_of_the_test_zone_that_is_sent_as("/api/dns_zones/other")

	then.it_was_refused()
}

func TestTarget_NothingIsWrittenBeforeTheTestZoneIsRead(t *testing.T) {
	// Until the zone was read and its marker checked, a write has no zone to go to.
	given, when, then := newTargetStage(t)

	given.the_test_zone_at_the_real_api("")

	when.the_guard_gets(http.MethodPost, "https://control.superspace.nl/api/dns_zones//records")

	then.it_was_refused()
}

func TestTarget_EverySenderOfTheScenariosPassesTheGuard(t *testing.T) {
	// The clients and raw have no transport of their own, so the guard sees what they send.
	_, when, then := newTargetStage(t)

	when.a_client_and_raw_delete_a_zone_outside_this_machine()

	then.the_guard_refused_both().
		and().the_client_says_that_nothing_was_sent()
}
