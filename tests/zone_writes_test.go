package e2e

import (
	"strings"
	"testing"
)

func TestZoneWrites_AZoneIsMadeSignedUnsignedAndDeleted(t *testing.T) {
	// The name comes back in lower case.
	_, when, then := newZoneWritesStage(t)

	when.a_zone_is_created("EXAMPLE.ORG")

	then.it_is_new_and_called("example.org")

	// Signing gives the zone a key.
	when.it_is_signed()

	then.it_has_a_key()

	// Unsigning takes the key away.
	when.it_is_unsigned()

	then.it_has_no_key()

	// A delete leaves nothing to read.
	when.it_is_deleted()

	then.it_is_gone()
}

func TestZoneWrites_ASecondZoneOfOneNameIsRefused(t *testing.T) {
	// A name has one zone, in any capitals.
	given, when, then := newZoneWritesStage(t)

	when.a_zone_is_created(strings.ToUpper(given.target.zone.Name))

	then.the_name_is_refused().
		and().the_list_holds_one_zone_called(given.target.zone.Name)
}

func TestZoneWrites_ADeleteTakesTheRecordsAlong(t *testing.T) {
	// Nothing asks whether the zone still holds records, and a new zone of that name does not get them back.
	given, when, then := newZoneWritesStage(t)

	given.a_zone("example.org").
		and().a_record_in_it()

	when.it_is_deleted()

	then.it_is_gone().
		and().a_zone_made_again_under_its_name_holds_nothing()
}

func TestZoneWrites_ASwitchWhoseAnswerIsLostEndsWithOneKey(t *testing.T) {
	// A switch is sent again after a 5xx, and a zone that is signed already keeps its key.
	given, when, then := newZoneWritesStage(t)

	given.a_zone("example.org").
		and().the_next_write_is_carried_out_and_answered_500()

	when.it_is_signed()

	then.it_has_a_key().
		and().the_switch_was_sent_twice().
		and().the_zone_holds_the_key_of_the_first_attempt()
}

func TestZoneWrites_ACreateWhoseAnswerIsLostIsNotSentAgain(t *testing.T) {
	// The zone may exist, so the error says to read the list of zones before creating it again.
	given, when, then := newZoneWritesStage(t)

	given.the_next_write_is_carried_out_and_answered_500()

	when.a_zone_is_created("example.org")

	then.the_zone_may_have_been_made().
		and().the_create_was_sent_once().
		and().the_list_holds_one_zone_called("example.org")
}
