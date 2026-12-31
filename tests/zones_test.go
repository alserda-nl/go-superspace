package e2e

import (
	"fmt"
	"strings"
	"testing"
)

func TestZones_AZoneIsFoundByNameInAnySpelling(t *testing.T) {
	// Capitals and a dot at the end do not matter.
	given, when, then := newZonesStage(t)

	when.the_zone_is_looked_up(fmt.Sprintf("%s.", strings.ToUpper(given.target.zone.Name)))

	then.the_zone_is_found()

	// A name without a zone.
	when.the_zone_is_looked_up(fmt.Sprintf("%s.%s", given.name("no-zone"), given.target.zone.Name))

	then.no_zone_is_found()
}

func TestZones_TwoZonesWithOneNameAreAmbiguous(t *testing.T) {
	// The client does not pick one of two zones.
	skipUnlessFake(t)
	given, when, then := newZonesStage(t)

	given.a_second_zone_of_the_same_name()

	when.the_zone_is_looked_up(given.target.zone.Name)

	then.the_name_is_ambiguous()
}

func TestZones_AListOf250ZonesTakesThreeRequests(t *testing.T) {
	// A page holds 100 zones at most.
	skipUnlessFake(t)
	given, when, then := newZonesStage(t)

	given.n_more_zones(249)

	when.the_zones_are_listed()

	then.the_list_holds_n_zones(250).
		and().the_api_was_asked_n_times(3)
}

func TestZones_AZoneIsReadWithItsRecordsAndNameservers(t *testing.T) {
	// The list leaves both out; reading the zone gives them.
	_, when, then := newZonesStage(t)

	when.the_zone_is_read()

	then.it_has_its_nameservers_and_records()
}

func TestZones_TheKeyOfASignedZoneIsRead(t *testing.T) {
	// The list gives the key of each signed zone. At the real API those are the account's own zones.
	given, when, then := newZonesStage(t)

	given.a_signed_zone_in_the_fake()

	when.the_zones_are_listed()

	then.every_signed_zone_has_its_key()
}
