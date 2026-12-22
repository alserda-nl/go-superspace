package e2e

import "testing"

func TestRecords_ARecordIsCreatedReadChangedAndDeleted(t *testing.T) {
	// The four calls for one record.
	given, when, then := newRecordsStage(t)

	when.a_record_is_created(given.address("www"))

	then.the_record_reads_as("192.0.2.1", 300)

	when.its_value_is_changed("192.0.2.2")

	then.the_record_reads_as("192.0.2.2", 300)

	when.it_is_deleted()

	then.the_record_is_gone()
}

func TestRecords_AChangeOfTheTTLKeepsTheValue(t *testing.T) {
	// Only the fields that are set are sent.
	given, when, then := newRecordsStage(t)

	given.a_record(given.address("www"))

	when.its_ttl_is_changed(600)

	then.the_record_reads_as("192.0.2.1", 600).
		and().the_change_sent_only(`{"dns_record":{"ttl":600}}`)
}

func TestRecords_TheSameRecordTwiceIsTwoRecords(t *testing.T) {
	// The API does not merge equal records.
	given, when, then := newRecordsStage(t)

	when.a_record_is_created(given.address("www")).
		and().a_record_is_created(given.address("www"))

	then.each_has_its_own_id().
		and().the_zone_holds_n_records_of_the_run(2)
}

func TestRecords_ASecondCNAMEOnANameIsAccepted(t *testing.T) {
	// Two CNAME records can share a name.
	given, when, then := newRecordsStage(t)

	given.a_record(given.alias("alias", "a.example.org"))

	when.a_record_is_created(given.alias("alias", "b.example.org"))

	then.the_zone_holds_n_records_of_the_run(2)
}

func TestRecords_TwoTypesOnOneName(t *testing.T) {
	cases := []struct {
		name   string
		first  string
		second string
	}{
		{
			name:   "a CNAME on the name of an A record",
			first:  "A",
			second: "CNAME",
		},
		{
			name:   "an A record on the name of a CNAME",
			first:  "CNAME",
			second: "A",
		},
		{
			name:   "a TXT record on the name of a CNAME",
			first:  "CNAME",
			second: "TXT",
		},
		{
			name:   "a CNAME on the name of a TXT record",
			first:  "TXT",
			second: "CNAME",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// A CNAME shares its name with no other type.
			given, when, then := newRecordsStage(t)

			given.a_record(given.of(testCase.first))

			when.a_record_is_created(given.of(testCase.second))

			then.the_create_is_refused_with("The record with the same name already exists.").
				and().the_zone_holds_n_records_of_the_run(1)
		})
	}
}

func TestRecords_ADeleteTwiceIsNotFoundTheSecondTime(t *testing.T) {
	// A record that is gone answers as one that never was.
	given, when, then := newRecordsStage(t)

	given.a_record(given.address("www")).
		and().it_was_deleted()

	when.it_is_deleted()

	then.the_delete_is_not_found()
}

func TestRecords_TenCreatesChangesAndDeletesAtTheSameMoment(t *testing.T) {
	// Writes to one zone at once do not undo each other.
	_, when, then := newRecordsStage(t)

	when.ten_records_are_created_at_once()

	then.the_zone_holds_the_ten_with("192.0.2.1")

	when.they_are_changed_at_once("192.0.2.2")

	then.the_zone_holds_the_ten_with("192.0.2.2")

	when.they_are_deleted_at_once()

	then.the_zone_holds_n_records_of_the_run(0)
}

func TestRecords_ARecordOfThePlatformIsReadAsItIs(t *testing.T) {
	// A record the platform wrote itself reads without an error.
	skipUnlessFake(t)
	given, when, then := newRecordsStage(t)

	given.the_platform_wrote_a_record_with_a_site_and_one_of_type_7()

	when.the_records_are_read()

	then.the_first_has_a_site().
		and().the_second_is_of_a_type_a_client_cannot_create()
}

func TestRecords_ARedirectsRecordRefusesAChange(t *testing.T) {
	// The error's code says why.
	skipUnlessFake(t)
	given, when, then := newRecordsStage(t)

	given.a_record(given.address("www")).
		and().a_redirect_manages_it()

	when.its_value_is_changed("192.0.2.2")

	then.the_change_is_refused_with_the_code("record_managed_by_redirect")
}
